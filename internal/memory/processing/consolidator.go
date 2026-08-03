package processing

import (
	"context"
	"errors"
	"sort"
	"time"

	"basic_agent/internal/memory/config"
	"basic_agent/internal/memory/domain"

	"github.com/google/uuid"
)

type MemoryConsolidator interface {
	Consolidate(
		ctx context.Context,
		scope domain.Scope,
		candidates []domain.MemoryCandidate,
		existing []domain.Memory,
		now time.Time,
	) ([]domain.ConsolidationAction, error)
	ModelName() string
}

type DeterministicConsolidator struct {
	cfg      config.Config
	resolver *MemoryConflictResolver
}

func NewDeterministicConsolidator(cfg config.Config, resolver *MemoryConflictResolver) *DeterministicConsolidator {
	if resolver == nil {
		resolver = NewMemoryConflictResolver()
	}
	return &DeterministicConsolidator{cfg: cfg, resolver: resolver}
}

func (c *DeterministicConsolidator) ModelName() string {
	return "deterministic-conflict-resolver-v1"
}

func (c *DeterministicConsolidator) Consolidate(
	_ context.Context,
	scope domain.Scope,
	candidates []domain.MemoryCandidate,
	existing []domain.Memory,
	now time.Time,
) ([]domain.ConsolidationAction, error) {
	if scope.Scope != domain.ScopeUser {
		return nil, errors.New("long-term memory consolidation only supports user scope")
	}
	for _, candidate := range candidates {
		if candidate.Scope != domain.ScopeUser || candidate.Type != domain.TypeUserPreference {
			return nil, errors.New("long-term memory consolidation only accepts user preferences")
		}
	}
	var actions []domain.ConsolidationAction
	active := make([]domain.Memory, 0, len(existing))
	for index := range existing {
		item := existing[index]
		if item.Scope != domain.ScopeUser || item.Type != domain.TypeUserPreference {
			continue
		}
		if item.Status != domain.StatusActive {
			continue
		}
		if item.ExpiresAt != nil && !item.ExpiresAt.After(now) {
			expired := item
			actions = append(actions, domain.ConsolidationAction{
				Operation: domain.OperationExpire, TargetMemory: &expired,
				Reason: "memory TTL elapsed before consolidation",
			})
			continue
		}
		active = append(active, item)
	}
	for _, candidate := range candidates {
		bestIndex := -1
		bestDecision := ConflictDistinct
		for index := range active {
			decision := c.resolver.Resolve(candidate, active[index])
			if conflictRank(decision) > conflictRank(bestDecision) {
				bestIndex = index
				bestDecision = decision
			}
			if decision == ConflictExact {
				break
			}
		}
		switch bestDecision {
		case ConflictExact:
			target := active[bestIndex]
			merged := mergeCandidateIntoMemory(target, candidate, now, false)
			operation := domain.OperationIgnore
			if len(merged.SourceMessageIDs) > len(target.SourceMessageIDs) {
				operation = domain.OperationUpdate
				active[bestIndex] = merged
			}
			actions = append(actions, domain.ConsolidationAction{
				Operation: operation, TargetMemory: &target, NewMemory: &merged,
				CandidateIDs: []string{candidate.ID}, Reason: "exact normalized duplicate",
			})
		case ConflictMerge:
			target := active[bestIndex]
			merged := mergeCandidateIntoMemory(target, candidate, now, true)
			active[bestIndex] = merged
			actions = append(actions, domain.ConsolidationAction{
				Operation: domain.OperationMerge, TargetMemory: &target, NewMemory: &merged,
				CandidateIDs: []string{candidate.ID}, Reason: "highly similar memory with additional evidence",
			})
		case ConflictSupersede:
			target := active[bestIndex]
			replacement := candidateToMemory(candidate, now, c.cfg.TTL.UserPreference)
			replacement.Key = target.Key
			active[bestIndex] = replacement
			actions = append(actions, domain.ConsolidationAction{
				Operation: domain.OperationSupersede, TargetMemory: &target, NewMemory: &replacement,
				CandidateIDs: []string{candidate.ID}, Reason: "newer conflicting evidence supersedes prior memory",
			})
		case ConflictReview:
			review := candidateToMemory(candidate, now, c.cfg.TTL.UserPreference)
			review.Status = domain.StatusPendingReview
			actions = append(actions, domain.ConsolidationAction{
				Operation: domain.OperationReview, NewMemory: &review,
				CandidateIDs: []string{candidate.ID}, Reason: "conflict could not be resolved safely",
			})
		default:
			for len(active) >= c.cfg.Limits.MaxActiveMemoriesPerUser {
				victimIndex := lowestValueMemoryMatching(active, nil)
				if victimIndex < 0 {
					break
				}
				victim := active[victimIndex]
				actions = append(actions, domain.ConsolidationAction{
					Operation: domain.OperationExpire, TargetMemory: &victim,
					Reason: "user memory limit reached; lowest-value memory expired",
				})
				active = append(active[:victimIndex], active[victimIndex+1:]...)
			}
			created := candidateToMemory(candidate, now, c.cfg.TTL.UserPreference)
			active = append(active, created)
			actions = append(actions, domain.ConsolidationAction{
				Operation: domain.OperationCreate, NewMemory: &created,
				CandidateIDs: []string{candidate.ID}, Reason: "distinct high-value candidate",
			})
		}
	}
	return actions, nil
}

func conflictRank(decision ConflictDecision) int {
	switch decision {
	case ConflictExact:
		return 5
	case ConflictSupersede:
		return 4
	case ConflictReview:
		return 3
	case ConflictMerge:
		return 2
	default:
		return 1
	}
}

func candidateToMemory(candidate domain.MemoryCandidate, now time.Time, ttl time.Duration) domain.Memory {
	sourceIDs := make([]string, 0, len(candidate.Evidence))
	for _, evidence := range candidate.Evidence {
		sourceIDs = append(sourceIDs, evidence.MessageID)
	}
	memory := domain.Memory{
		ID: uuid.NewString(), TenantID: candidate.TenantID, UserID: candidate.UserID,
		ProjectID: candidate.ProjectID, AgentID: candidate.AgentID,
		Scope: candidate.Scope, Type: candidate.Type, Content: candidate.Content,
		Origin:  domain.OriginAutomatic,
		Summary: candidate.Content, Importance: candidate.Importance,
		Confidence: candidate.Confidence, Status: domain.StatusActive,
		SourceSessionID: candidate.SourceSessionID, SourceMessageIDs: sourceIDs,
		Evidence:    append([]domain.MemoryEvidence(nil), candidate.Evidence...),
		ContentHash: candidate.ContentHash, Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	if candidate.Scope == domain.ScopeSession {
		memory.SessionID = candidate.SourceSessionID
	}
	if ttl > 0 {
		expires := now.Add(ttl)
		memory.ExpiresAt = &expires
	}
	domain.NormalizeMemoryPartition(&memory)
	return memory
}

func mergeCandidateIntoMemory(existing domain.Memory, candidate domain.MemoryCandidate, now time.Time, includeContent bool) domain.Memory {
	merged := existing
	if includeContent && len([]rune(candidate.Content)) > len([]rune(existing.Content)) {
		merged.Content = candidate.Content
		merged.Summary = candidate.Content
		merged.ContentHash = candidate.ContentHash
	}
	merged.Importance = max(existing.Importance, candidate.Importance)
	merged.Confidence = max(existing.Confidence, candidate.Confidence)
	merged.SourceMessageIDs = appendUnique(
		merged.SourceMessageIDs, evidenceMessageIDs(candidate.Evidence)...,
	)
	merged.Evidence = mergeEvidence(merged.Evidence, candidate.Evidence)
	merged.SourceSessionID = candidate.SourceSessionID
	merged.UpdatedAt = now
	return merged
}

func evidenceMessageIDs(evidence []domain.MemoryEvidence) []string {
	result := make([]string, 0, len(evidence))
	for _, item := range evidence {
		result = append(result, item.MessageID)
	}
	return result
}

func mergeEvidence(left, right []domain.MemoryEvidence) []domain.MemoryEvidence {
	seen := map[string]struct{}{}
	result := make([]domain.MemoryEvidence, 0, len(left)+len(right))
	for _, item := range append(append([]domain.MemoryEvidence(nil), left...), right...) {
		if _, ok := seen[item.MessageID]; ok {
			continue
		}
		seen[item.MessageID] = struct{}{}
		result = append(result, item)
	}
	return result
}

func appendUnique(values []string, additions ...string) []string {
	seen := map[string]struct{}{}
	for _, value := range values {
		seen[value] = struct{}{}
	}
	for _, value := range additions {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		values = append(values, value)
	}
	return values
}

func lowestValueMemoryMatching(memories []domain.Memory, match func(domain.Memory) bool) int {
	indexes := make([]int, 0, len(memories))
	for index := range memories {
		if match == nil || match(memories[index]) {
			indexes = append(indexes, index)
		}
	}
	if len(indexes) == 0 {
		return -1
	}
	sort.SliceStable(indexes, func(i, j int) bool {
		left := memories[indexes[i]]
		right := memories[indexes[j]]
		leftScore := left.Importance*0.6 + left.Confidence*0.3 + min(float64(left.UseCount)/100, 1)*0.1
		rightScore := right.Importance*0.6 + right.Confidence*0.3 + min(float64(right.UseCount)/100, 1)*0.1
		return leftScore < rightScore
	})
	return indexes[0]
}
