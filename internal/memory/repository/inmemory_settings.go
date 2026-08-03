package repository

import (
	"basic_agent/internal/memory/domain"
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

func (r *InMemoryRepository) GetUserSettings(
	ctx context.Context,
	tenantID, userID string,
	defaults domain.UserMemorySettings,
) (domain.UserMemorySettings, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(userID) == "" {
		return domain.UserMemorySettings{}, errors.New("tenant_id and user_id are required")
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	key := settingsKey(tenantID, userID)
	if s, ok := r.settings[key]; ok {
		return *s, nil
	}
	defaults.TenantID = tenantID
	defaults.UserID = userID
	return defaults, nil
}

func (r *InMemoryRepository) UpdateUserSettings(ctx context.Context, settings domain.UserMemorySettings) error {
	if strings.TrimSpace(settings.TenantID) == "" || strings.TrimSpace(settings.UserID) == "" {
		return errors.New("tenant_id and user_id are required")
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	settings.UpdatedAt = time.Now().UTC()
	cp := settings
	r.settings[settingsKey(settings.TenantID, settings.UserID)] = &cp
	return nil
}

func (r *InMemoryRepository) GetSessionState(
	ctx context.Context,
	scope domain.Scope,
	defaults domain.SessionMemoryPolicy,
) (domain.SessionState, error) {
	if err := scope.Validate(); err != nil {
		return domain.SessionState{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	key := sessionKey(scope.TenantID, scope.UserID, scope.SessionID)
	if s, ok := r.sessions[key]; ok {
		return *s, nil
	}
	return domain.SessionState{
		TenantID: scope.TenantID, UserID: scope.UserID,
		ProjectID: scope.ProjectID, AgentID: scope.AgentID,
		SessionID:   scope.SessionID,
		UseMemories: defaults.UseMemories, GenerateMemories: defaults.GenerateMemories,
	}, nil
}

func (r *InMemoryRepository) UpsertSessionState(ctx context.Context, state domain.SessionState) error {
	scope := domain.Scope{
		TenantID: state.TenantID, UserID: state.UserID, ProjectID: state.ProjectID,
		AgentID: state.AgentID, SessionID: state.SessionID, Scope: domain.ScopeSession,
	}
	if err := scope.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now().UTC()
	if state.CreatedAt.IsZero() {
		state.CreatedAt = now
	}
	if state.LastActivityAt.IsZero() {
		state.LastActivityAt = now
	}

	key := sessionKey(state.TenantID, state.UserID, state.SessionID)
	if existing, ok := r.sessions[key]; ok {
		// ExternalContext uses MAX semantics
		if existing.ExternalContext && !state.ExternalContext {
			state.ExternalContext = true
		}
		// LastExtractedAt uses COALESCE semantics
		if state.LastExtractedAt == nil && existing.LastExtractedAt != nil {
			state.LastExtractedAt = existing.LastExtractedAt
		}
	}
	cp := state
	r.sessions[key] = &cp
	return nil
}

func (r *InMemoryRepository) ListIdleSessions(
	ctx context.Context,
	before, after time.Time,
	limit int,
) ([]domain.SessionState, error) {
	if limit <= 0 {
		limit = 16
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	var result []domain.SessionState
	for _, s := range r.sessions {
		if s.LastActivityAt.After(before) || s.LastActivityAt.Before(after) {
			continue
		}
		if s.LastExtractedAt != nil && !s.LastExtractedAt.Before(s.LastActivityAt) {
			continue
		}
		result = append(result, *s)
	}
	sort.Slice(result, func(i, j int) bool {
		return result[i].LastActivityAt.Before(result[j].LastActivityAt)
	})
	if len(result) > limit {
		result = result[:limit]
	}
	return result, nil
}

func (r *InMemoryRepository) LoadExtractionSession(ctx context.Context, scope domain.Scope) (*domain.ExtractionSession, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	key := sessionKey(scope.TenantID, scope.UserID, scope.SessionID)
	s, ok := r.sessions[key]
	if !ok {
		return nil, fmt.Errorf("session %s: %w", scope.SessionID, ErrMemoryNotFound)
	}

	// InMemoryRepository has no thread/checkpoint storage, so we cannot
	// reconstruct the real conversation messages. We return the session
	// state with an empty message list. This means:
	//   - policy evidence checks will have no messages to match against,
	//     so RequireEvidence candidates will be accepted (no evidence to verify).
	//   - token threshold checks will see zero conversation tokens, which
	//     may cause idle sessions to be admitted earlier than intended.
	// Production deployments should use SQLiteRepository for accurate
	// extraction behavior.
	session := &domain.ExtractionSession{State: *s}
	return session, nil
}

func (r *InMemoryRepository) MarkSessionExtracted(ctx context.Context, scope domain.Scope, extractedAt time.Time) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	key := sessionKey(scope.TenantID, scope.UserID, scope.SessionID)
	s, ok := r.sessions[key]
	if !ok {
		return ErrMemoryNotFound
	}
	s.LastExtractedAt = &extractedAt
	return nil
}
