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

	"github.com/google/uuid"
)

func (r *SQLiteRepository) ListMemories(ctx context.Context, query domain.MemoryListQuery) ([]domain.Memory, error) {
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

func (r *SQLiteRepository) GetMemory(ctx context.Context, scope domain.Scope, id string) (*domain.Memory, error) {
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
	scope domain.Scope,
	item domain.Memory,
) (*domain.Memory, error) {
	domain.NormalizeScopePartition(&scope)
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
		scope.TenantID, scope.UserID, scope.Scope, item.Key, domain.StatusActive,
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
		if err := insertFormalMemory(ctx, tx, scope, &item, now); err != nil {
			return nil, fmt.Errorf("create explicit memory: %w", err)
		}
		action = domain.ConsolidationAction{
			Operation: domain.OperationCreate,
			NewMemory: &item,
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
		if err := updateFormalMemory(ctx, tx, scope, current.ID, &updated, now); err != nil {
			return nil, fmt.Errorf("update explicit memory: %w", err)
		}
		item = updated
		action = domain.ConsolidationAction{
			Operation:    domain.OperationUpdate,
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

func (r *SQLiteRepository) UpdateMemory(ctx context.Context, scope domain.Scope, id string, update domain.MemoryUpdate) (*domain.Memory, error) {
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	// Get within transaction to prevent lost updates
	current, err := scanMemory(tx.QueryRowContext(ctx, memorySelectSQL+
		" WHERE id = ? AND tenant_id = ? AND user_id = ?", id, scope.TenantID, scope.UserID))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrMemoryNotFound
		}
		return nil, fmt.Errorf("get memory in transaction: %w", err)
	}
	if update.Content != nil {
		current.Content = strings.TrimSpace(*update.Content)
		current.ContentHash = domain.ContentHash(current.Content)
	}
	if update.Summary != nil {
		current.Summary = strings.TrimSpace(*update.Summary)
	}
	if update.Importance != nil {
		current.Importance = domain.Clamp01(*update.Importance)
	}
	if update.Confidence != nil {
		current.Confidence = domain.Clamp01(*update.Confidence)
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
	result, err := tx.ExecContext(ctx, `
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
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}
	committed = true
	return current, nil
}

func (r *SQLiteRepository) DeleteMemory(ctx context.Context, scope domain.Scope, id string) error {
	if err := scope.Validate(); err != nil {
		return err
	}
	result, err := r.db.ExecContext(ctx, `
		UPDATE long_term_memories
		SET status = ?, version = version + 1, updated_at = ?
		WHERE id = ? AND tenant_id = ? AND user_id = ?`,
		domain.StatusDeleted, time.Now().Unix(), id, scope.TenantID, scope.UserID,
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

func (r *SQLiteRepository) ListRetrievalPool(ctx context.Context, scope domain.Scope, now time.Time, limit int) ([]domain.Memory, error) {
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
		scope.TenantID, scope.UserID, domain.StatusActive, now.Unix(),
		domain.ScopeUser, domain.TypeUserPreference,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("list retrieval pool: %w", err)
	}
	defer rows.Close()
	return scanMemories(rows)
}

func (r *SQLiteRepository) TouchUsage(ctx context.Context, scope domain.Scope, ids []string, usedAt time.Time) error {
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
			usedAt.Unix(), id, scope.TenantID, scope.UserID, domain.StatusActive,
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
		domain.StatusExpired, now.Unix(), domain.StatusActive, now.Unix(), lowValueBefore.Unix(),
	)
	if err != nil {
		return 0, fmt.Errorf("cleanup memories: %w", err)
	}
	return result.RowsAffected()
}
