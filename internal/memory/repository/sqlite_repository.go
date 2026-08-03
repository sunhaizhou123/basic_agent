package repository

import (
	"basic_agent/internal/memory/domain"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
)

var ErrMemoryNotFound = errors.New("memory not found")

// SQLiteRepository implements the full Repository interface using SQLite.
type SQLiteRepository struct {
	db *sql.DB
}

func NewSQLiteRepository(db *sql.DB) *SQLiteRepository {
	return &SQLiteRepository{db: db}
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

func scanMemory(row rowScanner) (*domain.Memory, error) {
	var memory domain.Memory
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

func scanMemories(rows *sql.Rows) ([]domain.Memory, error) {
	var memories []domain.Memory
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

func scanCandidate(row rowScanner) (*domain.MemoryCandidate, error) {
	var candidate domain.MemoryCandidate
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

func scanCandidates(rows *sql.Rows) ([]domain.MemoryCandidate, error) {
	var candidates []domain.MemoryCandidate
	for rows.Next() {
		candidate, err := scanCandidate(rows)
		if err != nil {
			return nil, err
		}
		candidates = append(candidates, *candidate)
	}
	return candidates, rows.Err()
}

func candidateScopeWhere(scope domain.Scope) (string, []any) {
	where := "tenant_id = ? AND user_id = ? AND scope = ?"
	args := []any{scope.TenantID, scope.UserID, scope.Scope}
	switch scope.Scope {
	case domain.ScopeProject, domain.ScopeUserProject:
		where += " AND project_id = ?"
		args = append(args, scope.ProjectID)
	case domain.ScopeAgent:
		where += " AND project_id = ? AND agent_id = ?"
		args = append(args, scope.ProjectID, scope.AgentID)
	case domain.ScopeSession:
		where += " AND source_session_id = ?"
		args = append(args, scope.SessionID)
	}
	return where, args
}

func scanSessionState(row rowScanner) (domain.SessionState, error) {
	var state domain.SessionState
	var use, generate, external, active, subagent, ephemeral, testSession, health, anonymous, archived int
	var created, activity int64
	var extracted sql.NullInt64
	err := row.Scan(
		&state.TenantID, &state.UserID, &state.ProjectID, &state.AgentID, &state.SessionID,
		&use, &generate, &external, &active, &subagent, &ephemeral, &testSession,
		&health, &anonymous, &archived, &created, &activity, &extracted,
	)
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

const jobSelectSQL = `
	SELECT id, type, tenant_id, user_id, project_id, agent_id, session_id, scope,
		status, payload_json, idempotency_key, attempts, max_attempts, run_after,
		locked_by, locked_until, created_at, updated_at
	FROM memory_jobs`

func scanJob(row rowScanner) (*domain.Job, error) {
	var job domain.Job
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
