package processing

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"basic_agent/internal/ctxmgr"
	"basic_agent/internal/memory/config"
	"basic_agent/internal/memory/domain"

	"github.com/google/uuid"
)

type MemoryPolicy struct {
	cfg       config.Config
	sanitizer *MemorySanitizer
	counter   ctxmgr.TokenCounter
}

func NewMemoryPolicy(cfg config.Config, sanitizer *MemorySanitizer, counter ctxmgr.TokenCounter) (*MemoryPolicy, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if sanitizer == nil || counter == nil {
		return nil, fmt.Errorf("memory sanitizer and token counter are required")
	}
	return &MemoryPolicy{cfg: cfg, sanitizer: sanitizer, counter: counter}, nil
}

func (p *MemoryPolicy) AdmitSession(session *domain.ExtractionSession, explicit bool, now time.Time) (bool, string) {
	return p.AdmitSessionForTrigger(session, explicit, false, now)
}

func (p *MemoryPolicy) AdmitSessionForTrigger(
	session *domain.ExtractionSession,
	explicit bool,
	force bool,
	now time.Time,
) (bool, string) {
	if session == nil {
		return false, "missing_session"
	}
	state := session.State
	if strings.TrimSpace(state.TenantID) == "" || strings.TrimSpace(state.UserID) == "" || state.Anonymous {
		return false, "anonymous_session"
	}
	if !state.GenerateMemories {
		return false, "generation_disabled"
	}
	if p.cfg.DisableGenerationOnExternalContext && state.ExternalContext {
		return false, "external_context"
	}
	if !explicit {
		if p.cfg.Extraction.ExcludeSubagentSessions && state.Subagent {
			return false, "subagent_session"
		}
		if p.cfg.Extraction.ExcludeEphemeral && state.Ephemeral {
			return false, "ephemeral_session"
		}
		if state.Test || state.HealthCheck {
			return false, "non_user_session"
		}
		if !force {
			if p.cfg.Extraction.ExcludeActiveSessions && state.Active {
				return false, "active_session"
			}
			if state.LastActivityAt.After(now.Add(-p.cfg.Extraction.IdleTimeout)) && !state.Archived {
				return false, "not_idle"
			}
		}
		if !state.CreatedAt.IsZero() && state.CreatedAt.Before(now.Add(-p.cfg.Extraction.MaxSessionAge)) {
			return false, "session_too_old"
		}
	}

	effective := effectiveMessages(session.Messages)
	if len(effective) < p.cfg.Extraction.MinMessages && !explicit && !force {
		return false, "too_few_messages"
	}
	tokens := 0
	for _, message := range effective {
		count, err := p.counter.CountText(message.Content)
		if err != nil {
			return false, "token_count_failed"
		}
		tokens += count
	}
	if tokens < p.cfg.Extraction.MinEffectiveTokens && !explicit && !force {
		return false, "too_few_tokens"
	}
	return true, ""
}

func (p *MemoryPolicy) FilterCandidates(
	ctx context.Context,
	session *domain.ExtractionSession,
	input []domain.MemoryCandidate,
	explicit bool,
	now time.Time,
) ([]domain.MemoryCandidate, map[string]int) {
	rejected := map[string]int{}
	if session == nil {
		rejected["missing_session"] = len(input)
		return nil, rejected
	}
	validEvidence := make(map[string]domain.SessionMessage, len(session.Messages))
	for _, message := range session.Messages {
		validEvidence[message.ID] = message
	}
	var accepted []domain.MemoryCandidate
	for _, candidate := range input {
		candidate.Content = strings.TrimSpace(candidate.Content)
		candidate.Reason = strings.TrimSpace(candidate.Reason)
		candidate.Explicit = explicit
		candidate.TenantID = session.State.TenantID
		candidate.UserID = session.State.UserID
		candidate.ProjectID = session.State.ProjectID
		candidate.AgentID = session.State.AgentID
		candidate.SourceSessionID = session.State.SessionID
		if candidate.ID == "" {
			candidate.ID = uuid.NewString()
		}
		if candidate.CreatedAt.IsZero() {
			candidate.CreatedAt = now.UTC()
		}
		if candidate.Decision == "" {
			candidate.Decision = domain.CandidatePending
		}
		if !domain.IsValidMemoryType(candidate.Type) || !domain.IsValidMemoryScope(candidate.Scope) {
			rejected["invalid_classification"]++
			continue
		}
		if candidate.Scope != domain.ScopeUser || candidate.Type != domain.TypeUserPreference {
			rejected["unsupported_user_memory"]++
			continue
		}
		normalizeCandidatePartition(&candidate)
		if err := candidate.ScopeKey().Validate(); err != nil {
			rejected["invalid_scope"]++
			continue
		}
		if candidate.Content == "" || isConversationNoise(candidate.Content) {
			rejected["low_value"]++
			continue
		}
		if candidate.Confidence < p.cfg.Policy.MinConfidence {
			rejected["low_confidence"]++
			continue
		}
		minImportance := p.cfg.Policy.MinImportance
		if explicit {
			minImportance = min(minImportance, 0.20)
		}
		if candidate.Importance < minImportance {
			rejected["low_importance"]++
			continue
		}
		if result, err := p.sanitizer.Check(ctx, candidate.Content+"\n"+candidate.Reason); err != nil {
			rejected["sanitizer_failed"]++
			continue
		} else if !result.Allowed {
			rejected["sensitive"]++
			continue
		}
		candidate.Evidence = validCandidateEvidence(candidate.Evidence, validEvidence)
		if p.cfg.Policy.RequireEvidence && len(candidate.Evidence) == 0 {
			rejected["missing_evidence"]++
			continue
		}
		candidate.ContentHash = domain.ContentHash(candidate.Content)
		candidate.IdempotencyKey = domain.CandidateIdempotencyKey(candidate)
		candidate.Importance = domain.Clamp01(candidate.Importance)
		candidate.Confidence = domain.Clamp01(candidate.Confidence)
		accepted = append(accepted, candidate)
	}
	sort.SliceStable(accepted, func(i, j int) bool {
		left := accepted[i].Importance * accepted[i].Confidence
		right := accepted[j].Importance * accepted[j].Confidence
		return left > right
	})
	if len(accepted) > p.cfg.Policy.MaxCandidatesPerSession {
		rejected["session_candidate_limit"] += len(accepted) - p.cfg.Policy.MaxCandidatesPerSession
		accepted = accepted[:p.cfg.Policy.MaxCandidatesPerSession]
	}
	return accepted, rejected
}

func effectiveMessages(messages []domain.SessionMessage) []domain.SessionMessage {
	result := make([]domain.SessionMessage, 0, len(messages))
	for _, message := range messages {
		if strings.TrimSpace(message.Content) == "" || message.Role == "tool" {
			continue
		}
		result = append(result, message)
	}
	return result
}

func validCandidateEvidence(input []domain.MemoryEvidence, messages map[string]domain.SessionMessage) []domain.MemoryEvidence {
	seen := map[string]struct{}{}
	var result []domain.MemoryEvidence
	for _, evidence := range input {
		message, ok := messages[evidence.MessageID]
		if !ok || message.Role == "tool" {
			continue
		}
		if _, duplicate := seen[evidence.MessageID]; duplicate {
			continue
		}
		seen[evidence.MessageID] = struct{}{}
		evidence.Role = message.Role
		result = append(result, evidence)
	}
	return result
}

func normalizeCandidatePartition(candidate *domain.MemoryCandidate) {
	switch candidate.Scope {
	case domain.ScopeUser:
		candidate.ProjectID = ""
		candidate.AgentID = ""
	case domain.ScopeProject, domain.ScopeUserProject:
		candidate.AgentID = ""
	case domain.ScopeAgent:
		// Agent memories retain project when one is selected.
	case domain.ScopeSession:
		// SourceSessionID is the session partition.
	}
}

func isConversationNoise(content string) bool {
	normalized := domain.NormalizeContent(content)
	if normalized == "" {
		return true
	}
	noise := map[string]struct{}{
		"你好": {}, "您好": {}, "谢谢": {}, "好的": {}, "ok": {}, "thanks": {},
		"hello": {}, "hi": {}, "任务完成": {}, "完成": {},
	}
	if _, ok := noise[normalized]; ok {
		return true
	}
	return strings.HasPrefix(normalized, "tool output") ||
		strings.HasPrefix(normalized, "command output")
}

var explicitMemoryIntentPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(?:请|帮我)?记住(?:：|:|\s|，|,|。|$)`),
	regexp.MustCompile(`(?i)以后都`),
	regexp.MustCompile(`(?i)从现在开始`),
	regexp.MustCompile(`(?i)这个项目(?:统一|以后|一律)`),
	regexp.MustCompile(`(?i)下次不要再`),
	regexp.MustCompile(`(?i)\bremember (?:that|this|my)\b`),
	regexp.MustCompile(`(?i)\bfrom now on\b`),
}

func DetectExplicitMemoryIntent(content string) bool {
	for _, pattern := range explicitMemoryIntentPatterns {
		if pattern.MatchString(content) {
			return true
		}
	}
	return false
}

var completionSignalPattern = regexp.MustCompile(`(?i)(?:任务|工作流|实现|修复|操作).{0,12}(?:已完成|完成了|成功结束)|\btask completed\b|\bworkflow completed\b`)

func DetectCompletionSignal(content string) bool {
	return completionSignalPattern.MatchString(content)
}
