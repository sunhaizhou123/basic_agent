package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cloudwego/eino/schema"
	"github.com/google/uuid"
)

var ErrMemoryNotFound = errors.New("memory not found")

type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
}

func (r *SQLiteRepository) ListMemories(ctx context.Context, query MemoryListQuery) ([]Memory, error) {
	if err := query.Scope.Validate(); err != nil {
		return nil, err
	}
	where := []string{"tenant_id = ?", "user_id = ?"}
	args := []any{query.Scope.TenantID, query.Scope.UserID}
	if query.Scope.ProjectID != "" {
		where = append(where, "project_id = ?")
		args = append(args, query.Scope.ProjectID)
	}
	if query.Scope.AgentID != "" {
		where = append(where, "agent_id = ?")
		args = append(args, query.Scope.AgentID)
	}
	if query.Scope.SessionID != "" {
		where = append(where, "session_id = ?")
		args = append(args, query.Scope.SessionID)
	}
	if query.Scope.Scope != "" {
		where = append(where, "scope = ?")
		args = append(args, query.Scope.Scope)
	}
	if query.Status != "" {
		where = append(where, "status = ?")
		args = append(args, query.Status)
	}
	if query.Type != "" {
		where = append(where, "type = ?")
		args = append(args, query.Type)
	}
	limit := query.Limit
	if limit <= 0 {
		limit = 500
	} else if limit > 10000 {
		limit = 10000
	}
	args = append(args, limit)
	rows, err := r.db.QueryContext(ctx, memorySelectSQL+" WHERE "+
		strings.Join(where, " AND ")+" ORDER BY updated_at DESC LIMIT ?", args...)
	if err != nil {
		return nil, fmt.Errorf("list memories: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

func (r *SQLiteRepository) GetMemory(ctx context.Context, scope Scope, id string) (*Memory, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	memory, err := scanMemory(r.db.QueryRowContext(ctx, memorySelectSQL+
		" WHERE id = ? AND tenant_id = ? AND user_id = ?", id, scope.TenantID, scope.UserID))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrMemoryNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get memory: %w", err)
	}
	return memory, nil
}

func (r *SQLiteRepository) UpsertExplicitMemory(
	ctx context.Context,
	scope Scope,
	item Memory,
) (*Memory, error) {
	normalizeScopePartition(&scope)
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(item.Key) == "" {
		return nil, errors.New("explicit memory key is required")
	}

	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	current, err := scanMemory(tx.QueryRowContext(ctx, memorySelectSQL+`
		WHERE tenant_id = ? AND user_id = ? AND scope = ? AND memory_key = ? AND status = ?
		ORDER BY updated_at DESC LIMIT 1`,
		scope.TenantID, scope.UserID, scope.Scope, item.Key, StatusActive,
	))
	if errors.Is(err, sql.ErrNoRows) {
		current = nil
	} else if err != nil {
		return nil, fmt.Errorf("find explicit memory: %w", err)
	}

	item.TenantID = scope.TenantID
	item.UserID = scope.UserID
	item.ProjectID = scope.ProjectID
	item.AgentID = scope.AgentID
	item.SessionID = scope.SessionID
	item.Scope = scope.Scope
	item.Status = StatusActive
	item.Origin = OriginExplicit
	item.Content = strings.TrimSpace(item.Content)
	item.Summary = strings.TrimSpace(item.Summary)
	if item.Summary == "" {
		item.Summary = item.Content
	}
	item.ContentHash = ContentHash(item.Content)
	if item.Importance <= 0 {
		item.Importance = 0.80
	}
	if item.Confidence <= 0 {
		item.Confidence = 1
	}

	var action ConsolidationAction
	if current == nil {
		if err := insertFormalMemory(ctx, tx, scope, &item, now); err != nil {
			return nil, fmt.Errorf("create explicit memory: %w", err)
		}
		action = ConsolidationAction{
			Operation: OperationCreate,
			NewMemory: &item,
			Reason:    "explicit memory write",
		}
	} else {
		updated := *current
		updated.Type = item.Type
		updated.Key = item.Key
		updated.Origin = OriginExplicit
		updated.Content = item.Content
		updated.Summary = item.Summary
		updated.Importance = item.Importance
		updated.Confidence = item.Confidence
		updated.ContentHash = item.ContentHash
		updated.ExpiresAt = item.ExpiresAt
		if err := updateFormalMemory(ctx, tx, scope, current.ID, &updated, now); err != nil {
			return nil, fmt.Errorf("update explicit memory: %w", err)
		}
		item = updated
		action = ConsolidationAction{
			Operation:    OperationUpdate,
			TargetMemory: current,
			NewMemory:    &item,
			Reason:       "explicit memory write",
		}
	}

	if err := insertMemoryAudit(
		ctx, tx, scope, action, "explicit", uuid.NewString(), now,
	); err != nil {
		return nil, fmt.Errorf("audit explicit memory: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &item, nil
}

func (r *SQLiteRepository) UpdateMemory(ctx context.Context, scope Scope, id string, update MemoryUpdate) (*Memory, error) {
	current, err := r.GetMemory(ctx, scope, id)
	if err != nil {
		return nil, err
	}
	if update.Content != nil {
		current.Content = strings.TrimSpace(*update.Content)
		current.ContentHash = ContentHash(current.Content)
	}
	if update.Summary != nil {
		current.Summary = strings.TrimSpace(*update.Summary)
	}
	if update.Importance != nil {
		current.Importance = clamp01(*update.Importance)
	}
	if update.Confidence != nil {
		current.Confidence = clamp01(*update.Confidence)
	}
	if update.Status != nil {
		current.Status = *update.Status
	}
	if update.ExpiresAt != nil {
		current.ExpiresAt = *update.ExpiresAt
	}
	current.Version++
	current.UpdatedAt = time.Now().UTC()

	sourceIDs, _ := json.Marshal(current.SourceMessageIDs)
	evidence, _ := json.Marshal(current.Evidence)
	var expires any
	if current.ExpiresAt != nil {
		expires = current.ExpiresAt.Unix()
	}
	result, err := r.db.ExecContext(ctx, `
		UPDATE long_term_memories SET content = ?, summary = ?, importance = ?, confidence = ?,
			status = ?, source_message_ids_json = ?, evidence_json = ?, content_hash = ?,
			version = ?, updated_at = ?, expires_at = ?
		WHERE id = ? AND tenant_id = ? AND user_id = ?`,
		current.Content, current.Summary, current.Importance, current.Confidence,
		current.Status, string(sourceIDs), string(evidence), current.ContentHash,
		current.Version, current.UpdatedAt.Unix(), expires,
		id, scope.TenantID, scope.UserID,
	)
	if err != nil {
		return nil, fmt.Errorf("update memory: %w", err)
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return nil, ErrMemoryNotFound
	}
	return current, nil
}

func (r *SQLiteRepository) DeleteMemory(ctx context.Context, scope Scope, id string) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `
		UPDATE long_term_memories
		SET status = ?, version = version + 1, updated_at = ?
		WHERE id = ? AND tenant_id = ? AND user_id = ?`,
		StatusDeleted, time.Now().Unix(), id, scope.TenantID, scope.UserID,
	)
	if err != nil {
		return fmt.Errorf("delete memory: %w", err)
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return ErrMemoryNotFound
	}
	return nil
}

func (r *SQLiteRepository) ListRetrievalPool(ctx context.Context, scope Scope, now time.Time, limit int) ([]Memory, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 5000 {
		limit = 2000
	}
	rows, err := r.db.QueryContext(ctx, memorySelectSQL+`
		WHERE tenant_id = ? AND user_id = ? AND status = ?
		  AND (expires_at IS NULL OR expires_at > ?)
		  AND scope = ? AND type = ?
		ORDER BY importance DESC, confidence DESC, updated_at DESC
		LIMIT ?`,
		scope.TenantID, scope.UserID, StatusActive, now.Unix(),
		ScopeUser, TypeUserPreference,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list retrieval pool: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

func (r *SQLiteRepository) TouchUsage(ctx context.Context, scope Scope, ids []string, usedAt time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	if err := scope.Validate(); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `
			UPDATE long_term_memories
			SET use_count = use_count + 1, last_used_at = ?, updated_at = updated_at
			WHERE id = ? AND tenant_id = ? AND user_id = ? AND status = ?`,
			usedAt.Unix(), id, scope.TenantID, scope.UserID, StatusActive,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (r *SQLiteRepository) Cleanup(ctx context.Context, now time.Time, lowValueBefore time.Time) (int64, error) {
	result, err := r.db.ExecContext(ctx, `
		UPDATE long_term_memories
		SET status = ?, version = version + 1, updated_at = ?
		WHERE status = ? AND (
			(expires_at IS NOT NULL AND expires_at <= ?)
			OR (importance < 0.35 AND confidence < 0.60
			    AND COALESCE(last_used_at, created_at) < ?)
		)`,
		StatusExpired, now.Unix(), StatusActive, now.Unix(), lowValueBefore.Unix(),
	)
	if err != nil {
		return 0, fmt.Errorf("cleanup memories: %w", err)
	}
	return result.RowsAffected()
}

func (r *SQLiteRepository) CreateCandidates(ctx context.Context, candidates []MemoryCandidate) error {
	if len(candidates) == 0 {
		return nil
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, candidate := range candidates {
		if err := candidate.ScopeKey().Validate(); err != nil {
			return err
		}
		evidence, err := json.Marshal(candidate.Evidence)
		if err != nil {
			return err
		}
		var processed any
		if candidate.ProcessedAt != nil {
			processed = candidate.ProcessedAt.Unix()
		}
		explicit := 0
		if candidate.Explicit {
			explicit = 1
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO memory_candidates (
				id, tenant_id, user_id, project_id, agent_id, source_session_id,
				content, type, scope, importance, confidence, evidence_json,
				decision, reason, content_hash, explicit, idempotency_key,
				created_at, processed_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			candidate.ID, candidate.TenantID, candidate.UserID, candidate.ProjectID,
			candidate.AgentID, candidate.SourceSessionID, candidate.Content,
			candidate.Type, candidate.Scope, candidate.Importance, candidate.Confidence,
			string(evidence), candidate.Decision, candidate.Reason, candidate.ContentHash,
			explicit, candidate.IdempotencyKey, candidate.CreatedAt.Unix(), processed,
		); err != nil {
			return fmt.Errorf("insert memory candidate: %w", err)
		}
	}
	return tx.Commit()
}

func (r *SQLiteRepository) ListPendingCandidates(ctx context.Context, scope Scope, limit int) ([]MemoryCandidate, error) {
	normalizeScopePartition(&scope)
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	where, args := candidateScopeWhere(scope)
	if limit <= 0 || limit > 10000 {
		limit = 256
	}
	args = append(args, TypeUserPreference, CandidatePending, limit)
	rows, err := r.db.QueryContext(ctx, candidateSelectSQL+" WHERE "+where+
		" AND type = ? AND decision = ? ORDER BY created_at ASC LIMIT ?", args...)
	if err != nil {
		return nil, fmt.Errorf("list pending candidates: %w", err)
	}
	defer rows.Close()
	return scanCandidates(rows)
}

func (r *SQLiteRepository) PendingCandidateScopes(ctx context.Context, threshold, limit int) ([]Scope, error) {
	if threshold <= 0 {
		threshold = 1
	}
	if limit <= 0 {
		limit = 100
	}
	rows, err := r.db.QueryContext(ctx, `
		SELECT tenant_id, user_id, project_id, agent_id, scope,
			CASE WHEN scope = 'session' THEN source_session_id ELSE '' END AS scope_session_id,
			COUNT(*)
		FROM memory_candidates
		WHERE decision = ? AND scope = ? AND type = ?
		GROUP BY tenant_id, user_id, project_id, agent_id, scope, scope_session_id
		HAVING COUNT(*) >= ?
		ORDER BY MIN(created_at)
		LIMIT ?`, CandidatePending, ScopeUser, TypeUserPreference, threshold, limit)
	if err != nil {
		return nil, fmt.Errorf("list candidate scopes: %w", err)
	}
	defer rows.Close()
	var scopes []Scope
	for rows.Next() {
		var scope Scope
		var count int
		if err := rows.Scan(
			&scope.TenantID, &scope.UserID, &scope.ProjectID, &scope.AgentID,
			&scope.Scope, &scope.SessionID, &count,
		); err != nil {
			return nil, err
		}
		scopes = append(scopes, scope)
	}
	return scopes, rows.Err()
}

func (r *SQLiteRepository) ApplyConsolidation(
	ctx context.Context,
	scope Scope,
	actions []ConsolidationAction,
	model string,
	idempotencyKey string,
) error {
	normalizeScopePartition(&scope)
	if err := scope.Validate(); err != nil {
		return err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UTC()
	for index, action := range actions {
		if err := applyConsolidationAction(ctx, tx, scope, action, now); err != nil {
			return err
		}
		auditAction := action
		if action.Operation == OperationExpire && action.TargetMemory != nil &&
			action.NewMemory == nil {
			after := *action.TargetMemory
			after.Status = StatusExpired
			after.Version++
			after.UpdatedAt = now
			auditAction.NewMemory = &after
		}
		if err := insertMemoryAudit(ctx, tx, scope, auditAction, model,
			fmt.Sprintf("%s:%d", idempotencyKey, index), now); err != nil {
			return err
		}
		decision := CandidateAccepted
		switch action.Operation {
		case OperationIgnore:
			decision = CandidateIgnored
		case OperationReview:
			decision = CandidateReview
		case OperationSupersede:
			decision = CandidateSuperseded
		}
		for _, candidateID := range action.CandidateIDs {
			scopeWhere, scopeArgs := candidateScopeWhere(scope)
			queryArgs := []any{decision, action.Reason, now.Unix(), candidateID}
			queryArgs = append(queryArgs, scopeArgs...)
			queryArgs = append(queryArgs, CandidatePending)
			result, err := tx.ExecContext(ctx, `
				UPDATE memory_candidates
				SET decision = ?, reason = ?, processed_at = ?
				WHERE id = ? AND `+scopeWhere+` AND decision = ?`, queryArgs...)
			if err != nil {
				return err
			}
			if affected, _ := result.RowsAffected(); affected == 0 {
				return fmt.Errorf("candidate %s was already processed or is outside scope", candidateID)
			}
		}
	}
	return tx.Commit()
}

func (r *SQLiteRepository) GetUserSettings(
	ctx context.Context,
	tenantID, userID string,
	defaults UserMemorySettings,
) (UserMemorySettings, error) {
	if strings.TrimSpace(tenantID) == "" || strings.TrimSpace(userID) == "" {
		return UserMemorySettings{}, errors.New("tenant_id and user_id are required")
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
		return UserMemorySettings{}, err
	}
	return UserMemorySettings{
		TenantID: tenantID, UserID: userID,
		Enabled: enabled != 0, UseMemories: use != 0, GenerateMemories: generate != 0,
		UpdatedAt: time.Unix(updated, 0).UTC(),
	}, nil
}

func (r *SQLiteRepository) UpdateUserSettings(ctx context.Context, settings UserMemorySettings) error {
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
	scope Scope,
	defaults SessionMemoryPolicy,
) (SessionState, error) {
	if err := scope.Validate(); err != nil {
		return SessionState{}, err
	}
	state := SessionState{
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
		return SessionState{}, err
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

func (r *SQLiteRepository) UpsertSessionState(ctx context.Context, state SessionState) error {
	scope := Scope{
		TenantID: state.TenantID, UserID: state.UserID, ProjectID: state.ProjectID,
		AgentID: state.AgentID, SessionID: state.SessionID, Scope: ScopeSession,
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
) ([]SessionState, error) {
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
	var states []SessionState
	for rows.Next() {
		state, err := scanSessionState(rows)
		if err != nil {
			return nil, err
		}
		states = append(states, state)
	}
	return states, rows.Err()
}

func (r *SQLiteRepository) LoadExtractionSession(ctx context.Context, scope Scope) (*ExtractionSession, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	state, err := r.GetSessionState(ctx, scope, SessionMemoryPolicy{})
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
		checkpoint, err := decodeStoredCheckpoint(
			[]byte(checkpointJSON.String), scope.UserID, scope.SessionID,
		)
		if err != nil {
			return nil, err
		}
		messages = checkpoint.Messages
	}
	session := &ExtractionSession{State: state}
	for index, message := range messages {
		if message == nil {
			continue
		}
		session.Messages = append(session.Messages, SessionMessage{
			ID:      fmt.Sprintf("%s:msg:%d", scope.SessionID, index),
			Role:    string(message.Role),
			Content: message.Content,
		})
	}
	return session, nil
}

func (r *SQLiteRepository) MarkSessionExtracted(ctx context.Context, scope Scope, extractedAt time.Time) error {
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

func (r *SQLiteRepository) EnqueueJob(ctx context.Context, job Job) (bool, error) {
	if err := job.Scope.Validate(); err != nil {
		return false, err
	}
	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	if job.Status == "" {
		job.Status = JobPending
	}
	if job.MaxAttempts <= 0 {
		job.MaxAttempts = 3
	}
	now := time.Now().UTC()
	if job.RunAfter.IsZero() {
		job.RunAfter = now
	}
	result, err := execWithBusyRetry(ctx, r.db, `
			INSERT OR IGNORE INTO memory_jobs (
				id, type, tenant_id, user_id, project_id, agent_id, session_id, scope,
				status, payload_json, idempotency_key, attempts, max_attempts,
				run_after, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		job.ID, job.Type, job.Scope.TenantID, job.Scope.UserID, job.Scope.ProjectID,
		job.Scope.AgentID, job.Scope.SessionID, job.Scope.Scope, job.Status,
		job.PayloadJSON, job.IdempotencyKey, job.Attempts, job.MaxAttempts,
		job.RunAfter.Unix(), now.Unix(), now.Unix(),
	)
	if err != nil {
		return false, fmt.Errorf("enqueue memory job: %w", err)
	}
	affected, _ := result.RowsAffected()
	return affected > 0, nil
}

func (r *SQLiteRepository) LeaseJobs(
	ctx context.Context,
	workerID string,
	now time.Time,
	lease time.Duration,
	limit int,
) ([]Job, error) {
	if strings.TrimSpace(workerID) == "" {
		return nil, errors.New("worker_id is required")
	}
	if limit <= 0 {
		limit = 4
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM memory_jobs
		WHERE (status IN (?, ?) OR (status = ? AND locked_until <= ?))
		  AND run_after <= ?
		  AND attempts < max_attempts
		  AND (locked_until IS NULL OR locked_until <= ?)
		ORDER BY created_at ASC
		LIMIT ?`,
		JobPending, JobFailed, JobRunning, now.Unix(),
		now.Unix(), now.Unix(), limit,
	)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	lockedUntil := now.Add(lease)
	var jobs []Job
	for _, id := range ids {
		result, err := tx.ExecContext(ctx, `
			UPDATE memory_jobs
			SET status = ?, locked_by = ?, locked_until = ?, attempts = attempts + 1, updated_at = ?
			WHERE id = ? AND (status IN (?, ?) OR (status = ? AND locked_until <= ?))
			  AND attempts < max_attempts
			  AND (locked_until IS NULL OR locked_until <= ?)
			  AND NOT EXISTS (
				SELECT 1 FROM memory_jobs AS active_job
				WHERE active_job.id <> memory_jobs.id
				  AND active_job.status = ?
				  AND active_job.locked_until > ?
				  AND active_job.type = memory_jobs.type
				  AND active_job.tenant_id = memory_jobs.tenant_id
				  AND active_job.user_id = memory_jobs.user_id
				  AND (
					(memory_jobs.type = ? AND active_job.session_id = memory_jobs.session_id)
					OR (memory_jobs.type = ?
						AND active_job.project_id = memory_jobs.project_id
						AND active_job.agent_id = memory_jobs.agent_id
						AND active_job.session_id = memory_jobs.session_id
						AND active_job.scope = memory_jobs.scope)
					OR memory_jobs.type = ?
				  )
			  )`,
			JobRunning, workerID, lockedUntil.Unix(), now.Unix(),
			id, JobPending, JobFailed, JobRunning, now.Unix(), now.Unix(),
			JobRunning, now.Unix(), JobExtract, JobConsolidate, JobCleanup,
		)
		if err != nil {
			return nil, err
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			continue
		}
		job, err := scanJob(tx.QueryRowContext(ctx, jobSelectSQL+" WHERE id = ?", id))
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, *job)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return jobs, nil
}

func (r *SQLiteRepository) CompleteJob(
	ctx context.Context,
	workerID, jobID string,
	completedAt time.Time,
) error {
	result, err := r.db.ExecContext(ctx, `
		UPDATE memory_jobs
		SET status = ?, locked_by = '', locked_until = NULL,
			completed_at = ?, updated_at = ?, error_code = '', error_message = ''
		WHERE id = ? AND status = ? AND locked_by = ?`,
		JobCompleted, completedAt.Unix(), completedAt.Unix(), jobID, JobRunning, workerID,
	)
	if err != nil {
		return err
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return errors.New("memory job lease lost")
	}
	return nil
}

func (r *SQLiteRepository) FailJob(
	ctx context.Context,
	workerID, jobID, errorCode, safeMessage string,
	retryAt time.Time,
) error {
	if len(safeMessage) > 256 {
		safeMessage = safeMessage[:256]
	}
	result, err := r.db.ExecContext(ctx, `
		UPDATE memory_jobs
		SET status = ?, locked_by = '', locked_until = NULL,
			run_after = ?, updated_at = ?, error_code = ?, error_message = ?
		WHERE id = ? AND status = ? AND locked_by = ?`,
		JobFailed, retryAt.Unix(), time.Now().Unix(), errorCode, safeMessage,
		jobID, JobRunning, workerID,
	)
	if err != nil {
		return err
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return errors.New("memory job lease lost")
	}
	return nil
}

const memorySelectSQL = `
	SELECT id, tenant_id, user_id, project_id, agent_id, session_id, scope, type,
		memory_key, origin, content, summary, importance, confidence, status, source_session_id,
		source_message_ids_json, evidence_json, content_hash, version, use_count,
		last_used_at, created_at, updated_at, expires_at, superseded_by
	FROM long_term_memories`

type rowScanner interface {
	Scan(dest ...any) error
}

func scanMemory(row rowScanner) (*Memory, error) {
	var memory Memory
	var sourceIDs, evidence string
	var lastUsed, expires sql.NullInt64
	var superseded sql.NullString
	var created, updated int64
	err := row.Scan(
		&memory.ID, &memory.TenantID, &memory.UserID, &memory.ProjectID, &memory.AgentID,
		&memory.SessionID, &memory.Scope, &memory.Type, &memory.Key, &memory.Origin,
		&memory.Content, &memory.Summary,
		&memory.Importance, &memory.Confidence, &memory.Status, &memory.SourceSessionID,
		&sourceIDs, &evidence, &memory.ContentHash, &memory.Version, &memory.UseCount,
		&lastUsed, &created, &updated, &expires, &superseded,
	)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(sourceIDs), &memory.SourceMessageIDs); err != nil {
		return nil, fmt.Errorf("decode memory source ids: %w", err)
	}
	if err := json.Unmarshal([]byte(evidence), &memory.Evidence); err != nil {
		return nil, fmt.Errorf("decode memory evidence: %w", err)
	}
	memory.CreatedAt = time.Unix(created, 0).UTC()
	memory.UpdatedAt = time.Unix(updated, 0).UTC()
	if lastUsed.Valid {
		value := time.Unix(lastUsed.Int64, 0).UTC()
		memory.LastUsedAt = &value
	}
	if expires.Valid {
		value := time.Unix(expires.Int64, 0).UTC()
		memory.ExpiresAt = &value
	}
	if superseded.Valid {
		memory.SupersededBy = &superseded.String
	}
	return &memory, nil
}

func scanMemories(rows *sql.Rows) ([]Memory, error) {
	var memories []Memory
	for rows.Next() {
		memory, err := scanMemory(rows)
		if err != nil {
			return nil, err
		}
		memories = append(memories, *memory)
	}
	return memories, rows.Err()
}

const candidateSelectSQL = `
	SELECT id, tenant_id, user_id, project_id, agent_id, source_session_id,
		content, type, scope, importance, confidence, evidence_json, decision,
		reason, content_hash, explicit, idempotency_key, created_at, processed_at
	FROM memory_candidates`

func scanCandidate(row rowScanner) (*MemoryCandidate, error) {
	var candidate MemoryCandidate
	var evidence string
	var explicit int
	var created int64
	var processed sql.NullInt64
	if err := row.Scan(
		&candidate.ID, &candidate.TenantID, &candidate.UserID, &candidate.ProjectID,
		&candidate.AgentID, &candidate.SourceSessionID, &candidate.Content,
		&candidate.Type, &candidate.Scope, &candidate.Importance, &candidate.Confidence,
		&evidence, &candidate.Decision, &candidate.Reason, &candidate.ContentHash,
		&explicit, &candidate.IdempotencyKey, &created, &processed,
	); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(evidence), &candidate.Evidence); err != nil {
		return nil, err
	}
	candidate.Explicit = explicit != 0
	candidate.CreatedAt = time.Unix(created, 0).UTC()
	if processed.Valid {
		value := time.Unix(processed.Int64, 0).UTC()
		candidate.ProcessedAt = &value
	}
	return &candidate, nil
}

func scanCandidates(rows *sql.Rows) ([]MemoryCandidate, error) {
	var candidates []MemoryCandidate
	for rows.Next() {
		candidate, err := scanCandidate(rows)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, *candidate)
	}
	return candidates, rows.Err()
}

func candidateScopeWhere(scope Scope) (string, []any) {
	where := "tenant_id = ? AND user_id = ? AND scope = ?"
	args := []any{scope.TenantID, scope.UserID, scope.Scope}
	switch scope.Scope {
	case ScopeProject, ScopeUserProject:
		where += " AND project_id = ?"
		args = append(args, scope.ProjectID)
	case ScopeAgent:
		where += " AND project_id = ? AND agent_id = ?"
		args = append(args, scope.ProjectID, scope.AgentID)
	case ScopeSession:
		where += " AND source_session_id = ?"
		args = append(args, scope.SessionID)
	}
	return where, args
}

func scanSessionState(row rowScanner) (SessionState, error) {
	var state SessionState
	var use, generate, external, active, subagent, ephemeral, testSession, health, anonymous, archived int
	var created, activity int64
	var extracted sql.NullInt64
	err := row.Scan(
		&state.TenantID, &state.UserID, &state.ProjectID, &state.AgentID, &state.SessionID,
		&use, &generate, &external, &active, &subagent, &ephemeral, &testSession,
		&health, &anonymous, &archived, &created, &activity, &extracted,
	)
	if err != nil {
		return SessionState{}, err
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

const jobSelectSQL = `
	SELECT id, type, tenant_id, user_id, project_id, agent_id, session_id, scope,
		status, payload_json, idempotency_key, attempts, max_attempts, run_after,
		locked_by, locked_until, created_at, updated_at
	FROM memory_jobs`

func scanJob(row rowScanner) (*Job, error) {
	var job Job
	var runAfter, created, updated int64
	var lockedUntil sql.NullInt64
	if err := row.Scan(
		&job.ID, &job.Type, &job.Scope.TenantID, &job.Scope.UserID,
		&job.Scope.ProjectID, &job.Scope.AgentID, &job.Scope.SessionID,
		&job.Scope.Scope, &job.Status, &job.PayloadJSON, &job.IdempotencyKey,
		&job.Attempts, &job.MaxAttempts, &runAfter, &job.LockedBy,
		&lockedUntil, &created, &updated,
	); err != nil {
		return nil, err
	}
	job.RunAfter = time.Unix(runAfter, 0).UTC()
	job.CreatedAt = time.Unix(created, 0).UTC()
	job.UpdatedAt = time.Unix(updated, 0).UTC()
	if lockedUntil.Valid {
		value := time.Unix(lockedUntil.Int64, 0).UTC()
		job.LockedUntil = &value
	}
	return &job, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}

func execWithBusyRetry(
	ctx context.Context,
	db *sql.DB,
	query string,
	args ...any,
) (sql.Result, error) {
	var result sql.Result
	var err error
	for attempt := 0; attempt < 8; attempt++ {
		result, err = db.ExecContext(ctx, query, args...)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "database is locked") {
			return result, err
		}
		timer := time.NewTimer(time.Duration(attempt+1) * 10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
	return result, err
}
