package memory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"

	"basic_agent/internal/ctxmgr"

	"github.com/google/uuid"
)

type MemoryPolicy struct {
	config    Config
	sanitizer *MemorySanitizer
	counter   ctxmgr.TokenCounter
}

func NewMemoryPolicy(config Config, sanitizer *MemorySanitizer, counter ctxmgr.TokenCounter) (*MemoryPolicy, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if sanitizer == nil || counter == nil {
		return nil, fmt.Errorf("memory sanitizer and token counter are required")
	}
	return &MemoryPolicy{config: config, sanitizer: sanitizer, counter: counter}, nil
}

func (p *MemoryPolicy) AdmitSession(session *ExtractionSession, explicit bool, now time.Time) (bool, string) {
	return p.AdmitSessionForTrigger(session, explicit, false, now)
}

func (p *MemoryPolicy) AdmitSessionForTrigger(
	session *ExtractionSession,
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
	if p.config.DisableGenerationOnExternalContext && state.ExternalContext {
		return false, "external_context"
	}
	if !explicit {
		if p.config.Extraction.ExcludeSubagentSessions && state.Subagent {
			return false, "subagent_session"
		}
		if p.config.Extraction.ExcludeEphemeral && state.Ephemeral {
			return false, "ephemeral_session"
		}
		if state.Test || state.HealthCheck {
			return false, "non_user_session"
		}
		if !force {
			if p.config.Extraction.ExcludeActiveSessions && state.Active {
				return false, "active_session"
			}
			if state.LastActivityAt.After(now.Add(-p.config.Extraction.IdleTimeout)) && !state.Archived {
				return false, "not_idle"
			}
		}
		if !state.CreatedAt.IsZero() && state.CreatedAt.Before(now.Add(-p.config.Extraction.MaxSessionAge)) {
			return false, "session_too_old"
		}
	}

	effective := effectiveMessages(session.Messages)
	if len(effective) < p.config.Extraction.MinMessages && !explicit && !force {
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
	if tokens < p.config.Extraction.MinEffectiveTokens && !explicit && !force {
		return false, "too_few_tokens"
	}
	return true, ""
}

func (p *MemoryPolicy) FilterCandidates(
	ctx context.Context,
	session *ExtractionSession,
	input []MemoryCandidate,
	explicit bool,
	now time.Time,
) ([]MemoryCandidate, map[string]int) {
	rejected := map[string]int{}
	if session == nil {
		rejected["missing_session"] = len(input)
		return nil, rejected
	}
	validEvidence := make(map[string]SessionMessage, len(session.Messages))
	for _, message := range session.Messages {
		validEvidence[message.ID] = message
	}
	var accepted []MemoryCandidate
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
			candidate.Decision = CandidatePending
		}
		if !IsValidMemoryType(candidate.Type) || !IsValidMemoryScope(candidate.Scope) {
			rejected["invalid_classification"]++
			continue
		}
		if candidate.Scope != ScopeUser || candidate.Type != TypeUserPreference {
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
		if candidate.Confidence < p.config.Policy.MinConfidence {
			rejected["low_confidence"]++
			continue
		}
		minImportance := p.config.Policy.MinImportance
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
		if p.config.Policy.RequireEvidence && len(candidate.Evidence) == 0 {
			rejected["missing_evidence"]++
			continue
		}
		candidate.ContentHash = ContentHash(candidate.Content)
		candidate.IdempotencyKey = CandidateIdempotencyKey(candidate)
		candidate.Importance = clamp01(candidate.Importance)
		candidate.Confidence = clamp01(candidate.Confidence)
		accepted = append(accepted, candidate)
	}
	sort.SliceStable(accepted, func(i, j int) bool {
		left := accepted[i].Importance * accepted[i].Confidence
		right := accepted[j].Importance * accepted[j].Confidence
		return left > right
	})
	if len(accepted) > p.config.Policy.MaxCandidatesPerSession {
		rejected["session_candidate_limit"] += len(accepted) - p.config.Policy.MaxCandidatesPerSession
		accepted = accepted[:p.config.Policy.MaxCandidatesPerSession]
	}
	return accepted, rejected
}

func effectiveMessages(messages []SessionMessage) []SessionMessage {
	result := make([]SessionMessage, 0, len(messages))
	for _, message := range messages {
		if strings.TrimSpace(message.Content) == "" || message.Role == "tool" {
			continue
		}
		result = append(result, message)
	}
	return result
}

func validCandidateEvidence(input []MemoryEvidence, messages map[string]SessionMessage) []MemoryEvidence {
	seen := map[string]struct{}{}
	var result []MemoryEvidence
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

func normalizeCandidatePartition(candidate *MemoryCandidate) {
	switch candidate.Scope {
	case ScopeUser:
		candidate.ProjectID = ""
		candidate.AgentID = ""
	case ScopeProject, ScopeUserProject:
		candidate.AgentID = ""
	case ScopeAgent:
		// Agent memories retain project when one is selected.
	case ScopeSession:
		// SourceSessionID is the session partition.
	}
}

var whitespacePattern = regexp.MustCompile(`\s+`)

func NormalizeContent(content string) string {
	var builder strings.Builder
	lastSpace := false
	for _, character := range strings.ToLower(strings.TrimSpace(content)) {
		if unicode.IsLetter(character) || unicode.IsDigit(character) {
			builder.WriteRune(character)
			lastSpace = false
			continue
		}
		if !lastSpace {
			builder.WriteByte(' ')
			lastSpace = true
		}
	}
	return whitespacePattern.ReplaceAllString(strings.TrimSpace(builder.String()), " ")
}

func ContentHash(content string) string {
	sum := sha256.Sum256([]byte(NormalizeContent(content)))
	return hex.EncodeToString(sum[:])
}

func CandidateIdempotencyKey(candidate MemoryCandidate) string {
	raw := strings.Join([]string{
		candidate.TenantID, candidate.UserID, candidate.ProjectID, candidate.AgentID,
		candidate.SourceSessionID, string(candidate.Scope), string(candidate.Type),
		candidate.ContentHash,
	}, "\x1f")
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func isConversationNoise(content string) bool {
	normalized := NormalizeContent(content)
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

func clamp01(value float64) float64 {
	switch {
	case value < 0:
		return 0
	case value > 1:
		return 1
	default:
		return value
	}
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
