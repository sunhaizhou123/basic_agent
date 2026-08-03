package repository

import (
	"basic_agent/internal/memory/domain"
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (r *InMemoryRepository) ListMemories(ctx context.Context, query domain.MemoryListQuery) ([]domain.Memory, error) {
	if err := query.Scope.Validate(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	limit := query.Limit
	if limit <= 0 {
		limit = 500
	} else if limit > 10000 {
		limit = 10000
	}

	var result []domain.Memory
	for _, m := range r.memories {
		if !matchMemoryScope(m, query.Scope) {
			continue
		}
		if query.Status != "" && m.Status != query.Status {
			continue
		}
		if query.Type != "" && m.Type != query.Type {
			continue
		}
		result = append(result, *m)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].UpdatedAt.After(result[j].UpdatedAt)
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (r *InMemoryRepository) GetMemory(ctx context.Context, scope domain.Scope, id string) (*domain.Memory, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	m, ok := r.memories[id]
	if !ok || m.TenantID != scope.TenantID || m.UserID != scope.UserID {
		return nil, ErrMemoryNotFound
	}
	cp := *m
	return &cp, nil
}

func (r *InMemoryRepository) UpsertExplicitMemory(ctx context.Context, scope domain.Scope, item domain.Memory) (*domain.Memory, error) {
	domain.NormalizeScopePartition(&scope)
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(item.Key) == "" {
		return nil, errors.New("explicit memory key is required")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now().UTC()

	// Find existing active memory with same key
	var current *domain.Memory
	for _, m := range r.memories {
		if m.TenantID == scope.TenantID && m.UserID == scope.UserID &&
			m.Scope == scope.Scope && m.Key == item.Key && m.Status == domain.StatusActive {
			current = m
			break
		}
	}

	item.TenantID = scope.TenantID
	item.UserID = scope.UserID
	item.ProjectID = scope.ProjectID
	item.AgentID = scope.AgentID
	item.SessionID = scope.SessionID
	item.Scope = scope.Scope
	item.Status = domain.StatusActive
	item.Origin = domain.OriginExplicit
	item.Content = strings.TrimSpace(item.Content)
	item.Summary = strings.TrimSpace(item.Summary)
	if item.Summary == "" {
		item.Summary = item.Content
	}
	item.ContentHash = domain.ContentHash(item.Content)
	if item.Importance <= 0 {
		item.Importance = 0.80
	}
	if item.Confidence <= 0 {
		item.Confidence = 1
	}

	var action domain.ConsolidationAction
	if current == nil {
		if item.ID == "" {
			item.ID = uuid.NewString()
		}
		if item.Version <= 0 {
			item.Version = 1
		}
		item.CreatedAt = now
		item.UpdatedAt = now
		normalizeMemoryPartition(&item)
		cp := item
		r.memories[cp.ID] = &cp
		action = domain.ConsolidationAction{
			Operation: domain.OperationCreate,
			NewMemory: &cp,
			Reason:    "explicit memory write",
		}
	} else {
		updated := *current
		updated.Type = item.Type
		updated.Key = item.Key
		updated.Origin = domain.OriginExplicit
		updated.Content = item.Content
		updated.Summary = item.Summary
		updated.Importance = item.Importance
		updated.Confidence = item.Confidence
		updated.ContentHash = item.ContentHash
		updated.ExpiresAt = item.ExpiresAt
		updated.Version++
		updated.UpdatedAt = now
		r.memories[updated.ID] = &updated
		item = updated
		action = domain.ConsolidationAction{
			Operation:    domain.OperationUpdate,
			TargetMemory: current,
			NewMemory:    &updated,
			Reason:       "explicit memory write",
		}
	}

	r.appendAudit(scope, action, "explicit", uuid.NewString(), now)
	return &item, nil
}

func (r *InMemoryRepository) UpdateMemory(ctx context.Context, scope domain.Scope, id string, update domain.MemoryUpdate) (*domain.Memory, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	current, ok := r.memories[id]
	if !ok || current.TenantID != scope.TenantID || current.UserID != scope.UserID {
		return nil, ErrMemoryNotFound
	}

	updated := *current
	if update.Content != nil {
		updated.Content = strings.TrimSpace(*update.Content)
		updated.ContentHash = domain.ContentHash(updated.Content)
	}
	if update.Summary != nil {
		updated.Summary = strings.TrimSpace(*update.Summary)
	}
	if update.Importance != nil {
		updated.Importance = domain.Clamp01(*update.Importance)
	}
	if update.Confidence != nil {
		updated.Confidence = domain.Clamp01(*update.Confidence)
	}
	if update.Status != nil {
		updated.Status = *update.Status
	}
	if update.ExpiresAt != nil {
		updated.ExpiresAt = *update.ExpiresAt
	}
	updated.Version++
	updated.UpdatedAt = time.Now().UTC()

	r.memories[id] = &updated
	return &updated, nil
}

func (r *InMemoryRepository) DeleteMemory(ctx context.Context, scope domain.Scope, id string) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	m, ok := r.memories[id]
	if !ok || m.TenantID != scope.TenantID || m.UserID != scope.UserID {
		return ErrMemoryNotFound
	}
	m.Status = domain.StatusDeleted
	m.Version++
	m.UpdatedAt = time.Now().UTC()
	return nil
}

func (r *InMemoryRepository) ListRetrievalPool(ctx context.Context, scope domain.Scope, now time.Time, limit int) ([]domain.Memory, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	if limit <= 0 || limit > 5000 {
		limit = 2000
	}

	var result []domain.Memory
	for _, m := range r.memories {
		if m.TenantID != scope.TenantID || m.UserID != scope.UserID {
			continue
		}
		if m.Status != domain.StatusActive {
			continue
		}
		if m.ExpiresAt != nil && !m.ExpiresAt.After(now) {
			continue
		}
		if m.Scope != domain.ScopeUser || m.Type != domain.TypeUserPreference {
			continue
		}
		result = append(result, *m)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Importance != result[j].Importance {
			return result[i].Importance > result[j].Importance
		}
		if result[i].Confidence != result[j].Confidence {
			return result[i].Confidence > result[j].Confidence
		}
		return result[i].UpdatedAt.After(result[j].UpdatedAt)
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (r *InMemoryRepository) TouchUsage(ctx context.Context, scope domain.Scope, ids []string, usedAt time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	if err := scope.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, id := range ids {
		m, ok := r.memories[id]
		if !ok || m.TenantID != scope.TenantID || m.UserID != scope.UserID || m.Status != domain.StatusActive {
			continue
		}
		m.UseCount++
		m.LastUsedAt = &usedAt
	}
	return nil
}

func (r *InMemoryRepository) Cleanup(ctx context.Context, now time.Time, lowValueBefore time.Time) (int64, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	var count int64
	for _, m := range r.memories {
		if m.Status != domain.StatusActive {
			continue
		}
		expired := m.ExpiresAt != nil && !m.ExpiresAt.After(now)
		lowValue := m.Importance < 0.35 && m.Confidence < 0.60
		var lastActivity time.Time
		if m.LastUsedAt != nil {
			lastActivity = *m.LastUsedAt
		} else {
			lastActivity = m.CreatedAt
		}
		stale := lowValue && lastActivity.Before(lowValueBefore)
		if expired || stale {
			m.Status = domain.StatusExpired
			m.Version++
			m.UpdatedAt = now
			count++
		}
	}
	return count, nil
}
