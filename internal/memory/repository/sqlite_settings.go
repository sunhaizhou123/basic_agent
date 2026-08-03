package repository

import (
	"basic_agent/internal/memory/checkpoint"
	"basic_agent/internal/memory/domain"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
)

func (r *SQLiteRepository) GetUserSettings(
	ctx context.Context,
	tenantID, userID string,
	defaults domain.UserMemorySettings,
) (domain.UserMemorySettings, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(userID) == "" {
		return domain.UserMemorySettings{}, errors.New("tenant_id and user_id are required")
	}
	var enabled, use, generate int
	var updated int64
	err := r.db.QueryRowContext(ctx, `
		SELECT enabled, use_memories, generate_memories, updated_at
		FROM memory_settings WHERE tenant_id = ? AND user_id = ?`,
		tenantID, userID,
	).Scan(&enabled, &use, &generate, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		defaults.TenantID = tenantID
		defaults.UserID = userID
		return defaults, nil
	}
	if err != nil {
		return domain.UserMemorySettings{}, err
	}
	return domain.UserMemorySettings{
		TenantID: tenantID, UserID: userID,
		Enabled: enabled != 0, UseMemories: use != 0, GenerateMemories: generate != 0,
		UpdatedAt: time.Unix(updated, 0).UTC(),
	}, nil
}

func (r *SQLiteRepository) UpdateUserSettings(ctx context.Context, settings domain.UserMemorySettings) error {
	if strings.TrimSpace(settings.TenantID) == "" || strings.TrimSpace(settings.UserID) == "" {
		return errors.New("tenant_id and user_id are required")
	}
	settings.UpdatedAt = time.Now().UTC()
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO memory_settings (
			tenant_id, user_id, enabled, use_memories, generate_memories, updated_at
		) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(tenant_id, user_id) DO UPDATE SET
			enabled = excluded.enabled,
			use_memories = excluded.use_memories,
			generate_memories = excluded.generate_memories,
			updated_at = excluded.updated_at`,
		settings.TenantID, settings.UserID, boolInt(settings.Enabled),
		boolInt(settings.UseMemories), boolInt(settings.GenerateMemories),
		settings.UpdatedAt.Unix(),
	)
	return err
}

func (r *SQLiteRepository) GetSessionState(
	ctx context.Context,
	scope domain.Scope,
	defaults domain.SessionMemoryPolicy,
) (domain.SessionState, error) {
	if err := scope.Validate(); err != nil {
		return domain.SessionState{}, err
	}
	state := domain.SessionState{
		TenantID: scope.TenantID, UserID: scope.UserID, ProjectID: scope.ProjectID,
		AgentID: scope.AgentID, SessionID: scope.SessionID,
		UseMemories: defaults.UseMemories, GenerateMemories: defaults.GenerateMemories,
	}
	var use, generate, external, active, subagent, ephemeral, testSession, health, anonymous, archived int
	var created, activity int64
	var extracted sql.NullInt64
	err := r.db.QueryRowContext(ctx, `
		SELECT project_id, agent_id, use_memories, generate_memories, external_context,
			active, subagent, ephemeral, test_session, health_check, anonymous, archived,
			created_at, last_activity_at, last_extracted_at
		FROM memory_sessions
		WHERE tenant_id = ? AND user_id = ? AND session_id = ?`,
		scope.TenantID, scope.UserID, scope.SessionID,
	).Scan(&state.ProjectID, &state.AgentID, &use, &generate, &external,
		&active, &subagent, &ephemeral, &testSession, &health, &anonymous, &archived,
		&created, &activity, &extracted)
	if errors.Is(err, sql.ErrNoRows) {
		return state, nil
	}
	if err != nil {
		return domain.SessionState{}, err
	}
	state.UseMemories = use != 0
	state.GenerateMemories = generate != 0
	state.ExternalContext = external != 0
	state.Active = active != 0
	state.Subagent = subagent != 0
	state.Ephemeral = ephemeral != 0
	state.Test = testSession != 0
	state.HealthCheck = health != 0
	state.Anonymous = anonymous != 0
	state.Archived = archived != 0
	state.CreatedAt = time.Unix(created, 0).UTC()
	state.LastActivityAt = time.Unix(activity, 0).UTC()
	if extracted.Valid {
		value := time.Unix(extracted.Int64, 0).UTC()
		state.LastExtractedAt = &value
	}
	return state, nil
}

func (r *SQLiteRepository) UpsertSessionState(ctx context.Context, state domain.SessionState) error {
	scope := domain.Scope{
		TenantID: state.TenantID, UserID: state.UserID, ProjectID: state.ProjectID,
		AgentID: state.AgentID, SessionID: state.SessionID, Scope: domain.ScopeSession,
	}
	if err := scope.Validate(); err != nil {
		return err
	}
	now := time.Now().UTC()
	if state.CreatedAt.IsZero() {
		state.CreatedAt = now
	}
	if state.LastActivityAt.IsZero() {
		state.LastActivityAt = now
	}
	var extracted any
	if state.LastExtractedAt != nil {
		extracted = state.LastExtractedAt.Unix()
	}
	_, err := r.db.ExecContext(ctx, `
		INSERT INTO memory_sessions (
			tenant_id, user_id, project_id, agent_id, session_id,
			use_memories, generate_memories, external_context, active,
			subagent, ephemeral, test_session, health_check, anonymous, archived,
			created_at, last_activity_at, last_extracted_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(tenant_id, user_id, session_id) DO UPDATE SET
			project_id = excluded.project_id,
			agent_id = excluded.agent_id,
			use_memories = excluded.use_memories,
			generate_memories = excluded.generate_memories,
			external_context = MAX(memory_sessions.external_context, excluded.external_context),
			active = excluded.active,
			subagent = excluded.subagent,
			ephemeral = excluded.ephemeral,
			test_session = excluded.test_session,
			health_check = excluded.health_check,
			anonymous = excluded.anonymous,
			archived = excluded.archived,
			last_activity_at = excluded.last_activity_at,
			last_extracted_at = COALESCE(excluded.last_extracted_at, memory_sessions.last_extracted_at)`,
		state.TenantID, state.UserID, state.ProjectID, state.AgentID, state.SessionID,
		boolInt(state.UseMemories), boolInt(state.GenerateMemories),
		boolInt(state.ExternalContext), boolInt(state.Active), boolInt(state.Subagent),
		boolInt(state.Ephemeral), boolInt(state.Test), boolInt(state.HealthCheck),
		boolInt(state.Anonymous), boolInt(state.Archived), state.CreatedAt.Unix(),
		state.LastActivityAt.Unix(), extracted,
	)
	return err
}

func (r *SQLiteRepository) ListIdleSessions(
	ctx context.Context,
	before, after time.Time,
	limit int,
) ([]domain.SessionState, error) {
	if limit <= 0 {
		limit = 16
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT tenant_id, user_id, project_id, agent_id, session_id,
			use_memories, generate_memories, external_context, active,
			subagent, ephemeral, test_session, health_check, anonymous, archived,
			created_at, last_activity_at, last_extracted_at
		FROM memory_sessions
		WHERE last_activity_at <= ? AND last_activity_at >= ?
		  AND (last_extracted_at IS NULL OR last_extracted_at < last_activity_at)
		ORDER BY last_activity_at ASC
		LIMIT ?`, before.Unix(), after.Unix(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var states []domain.SessionState
	for rows.Next() {
		state, err := scanSessionState(rows)
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, rows.Err()
}

func (r *SQLiteRepository) LoadExtractionSession(ctx context.Context, scope domain.Scope) (*domain.ExtractionSession, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	state, err := r.GetSessionState(ctx, scope, domain.SessionMemoryPolicy{})
	if err != nil {
		return nil, err
	}
	var checkpointJSON sql.NullString
	err = r.db.QueryRowContext(ctx, `
		SELECT checkpoint_json FROM threads WHERE id = ? AND user_id = ?`,
		scope.SessionID, scope.UserID,
	).Scan(&checkpointJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("session %s: %w", scope.SessionID, ErrMemoryNotFound)
	}
	if err != nil {
		return nil, err
	}
	var messages []*schema.Message
	if checkpointJSON.Valid && strings.TrimSpace(checkpointJSON.String) != "" {
		checkpoint, err := checkpoint.DecodeStoredCheckpoint(
			[]byte(checkpointJSON.String), scope.UserID, scope.SessionID,
		)
		if err != nil {
			return nil, err
		}
		messages = checkpoint.Messages
	}
	session := &domain.ExtractionSession{State: state}
	for index, message := range messages {
		if message == nil {
			continue
		}
		session.Messages = append(session.Messages, domain.SessionMessage{
			ID:      fmt.Sprintf("%s:msg:%d", scope.SessionID, index),
			Role:    string(message.Role),
			Content: message.Content,
		})
	}
	return session, nil
}

func (r *SQLiteRepository) MarkSessionExtracted(ctx context.Context, scope domain.Scope, extractedAt time.Time) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `
		UPDATE memory_sessions SET last_extracted_at = ?
		WHERE tenant_id = ? AND user_id = ? AND session_id = ?`,
		extractedAt.Unix(), scope.TenantID, scope.UserID, scope.SessionID,
	)
	if err != nil {
		return err
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return ErrMemoryNotFound
	}
	return nil
}
