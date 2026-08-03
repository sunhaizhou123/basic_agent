package repository

import (
	"basic_agent/internal/memory/domain"
	"context"
	"fmt"
	"sort"
	"time"
)

func (r *InMemoryRepository) CreateCandidates(ctx context.Context, candidates []domain.MemoryCandidate) error {
	if len(candidates) == 0 {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, candidate := range candidates {
		if err := candidate.ScopeKey().Validate(); err != nil {
			return err
		}
		if _, exists := r.candidates[candidate.ID]; exists {
			continue // INSERT OR IGNORE semantics
		}
		cp := candidate
		r.candidates[cp.ID] = &cp
	}
	return nil
}

func (r *InMemoryRepository) ListPendingCandidates(ctx context.Context, scope domain.Scope, limit int) ([]domain.MemoryCandidate, error) {
	domain.NormalizeScopePartition(&scope)
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	if limit <= 0 || limit > 10000 {
		limit = 256
	}

	var result []domain.MemoryCandidate
	for _, c := range r.candidates {
		if !matchCandidateScope(c, scope) {
			continue
		}
		if c.Type != domain.TypeUserPreference || c.Decision != domain.CandidatePending {
			continue
		}
		result = append(result, *c)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].CreatedAt.Before(result[j].CreatedAt)
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (r *InMemoryRepository) PendingCandidateScopes(ctx context.Context, threshold, limit int) ([]domain.Scope, error) {
	if threshold <= 0 {
		threshold = 1
	}
	if limit <= 0 {
		limit = 100
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	// Group pending candidates by scope
	type scopeKey struct {
		TenantID  string
		UserID    string
		ProjectID string
		AgentID   string
		Scope     domain.MemoryScope
		SessionID string
	}
	counts := make(map[scopeKey]int)
	minCreated := make(map[scopeKey]time.Time)
	for _, c := range r.candidates {
		if c.Decision != domain.CandidatePending || c.Scope != domain.ScopeUser || c.Type != domain.TypeUserPreference {
			continue
		}
		key := scopeKey{
			TenantID: c.TenantID, UserID: c.UserID,
			ProjectID: c.ProjectID, AgentID: c.AgentID,
			Scope: c.Scope, SessionID: c.SourceSessionID,
		}
		counts[key]++
		if existing, ok := minCreated[key]; !ok || c.CreatedAt.Before(existing) {
			minCreated[key] = c.CreatedAt
		}
	}

	// Filter by threshold and sort by earliest created_at
	var qualified []scopeKey
	for key, count := range counts {
		if count >= threshold {
			qualified = append(qualified, key)
		}
	}
	sort.Slice(qualified, func(i, j int) bool {
		return minCreated[qualified[i]].Before(minCreated[qualified[j]])
	})
	if len(qualified) > limit {
		qualified = qualified[:limit]
	}

	var scopes []domain.Scope
	for _, key := range qualified {
		scopes = append(scopes, domain.Scope{
			TenantID: key.TenantID, UserID: key.UserID,
			ProjectID: key.ProjectID, AgentID: key.AgentID,
			SessionID: key.SessionID, Scope: key.Scope,
		})
	}
	return scopes, nil
}

func (r *InMemoryRepository) ApplyConsolidation(
	ctx context.Context,
	scope domain.Scope,
	actions []domain.ConsolidationAction,
	model string,
	idempotencyKey string,
) error {
	domain.NormalizeScopePartition(&scope)
	if err := scope.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now().UTC()
	for index, action := range actions {
		if err := r.applyConsolidationActionLocked(scope, action, now); err != nil {
			return err
		}
		auditAction := action
		if action.Operation == domain.OperationExpire && action.TargetMemory != nil && action.NewMemory == nil {
			after := *action.TargetMemory
			after.Status = domain.StatusExpired
			after.Version++
			after.UpdatedAt = now
			auditAction.NewMemory = &after
		}
		r.appendAudit(scope, auditAction, model, fmt.Sprintf("%s:%d", idempotencyKey, index), now)

		decision := domain.CandidateAccepted
		switch action.Operation {
		case domain.OperationIgnore:
			decision = domain.CandidateIgnored
		case domain.OperationReview:
			decision = domain.CandidateReview
		case domain.OperationSupersede:
			decision = domain.CandidateSuperseded
		}

		for _, candidateID := range action.CandidateIDs {
			c, ok := r.candidates[candidateID]
			if !ok || !matchCandidateScope(c, scope) || c.Decision != domain.CandidatePending {
				return fmt.Errorf("candidate %s was already processed or is outside scope", candidateID)
			}
			c.Decision = decision
			c.Reason = action.Reason
			processedAt := now
			c.ProcessedAt = &processedAt
		}
	}
	return nil
}
