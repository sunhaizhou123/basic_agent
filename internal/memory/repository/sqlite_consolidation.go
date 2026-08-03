package repository

import (
	"basic_agent/internal/memory/domain"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

func applyConsolidationAction(
	ctx context.Context,
	tx *sql.Tx,
	scope domain.Scope,
	action domain.ConsolidationAction,
	now time.Time,
) error {
	switch action.Operation {
	case domain.OperationCreate:
		if action.NewMemory == nil {
			return errors.New("CREATE requires new_memory")
		}
		return insertFormalMemory(ctx, tx, scope, action.NewMemory, now)
	case domain.OperationUpdate, domain.OperationMerge:
		if action.TargetMemory == nil || action.NewMemory == nil {
			return fmt.Errorf("%s requires target_memory and new_memory", action.Operation)
		}
		return updateFormalMemory(ctx, tx, scope, action.TargetMemory.ID, action.NewMemory, now)
	case domain.OperationSupersede:
		if action.TargetMemory == nil || action.NewMemory == nil {
			return errors.New("SUPERSEDE requires target_memory and new_memory")
		}
		if action.NewMemory.ID == "" {
			action.NewMemory.ID = uuid.NewString()
		}
		result, err := tx.ExecContext(ctx, `
			UPDATE long_term_memories
			SET status = ?, superseded_by = ?, version = version + 1, updated_at = ?
			WHERE id = ? AND tenant_id = ? AND user_id = ? AND status = ?`,
			domain.StatusSuperseded, action.NewMemory.ID, now.Unix(), action.TargetMemory.ID,
			scope.TenantID, scope.UserID, domain.StatusActive,
		)
		if err != nil {
			return err
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			return ErrMemoryNotFound
		}
		return insertFormalMemory(ctx, tx, scope, action.NewMemory, now)
	case domain.OperationExpire:
		if action.TargetMemory == nil {
			return errors.New("EXPIRE requires target_memory")
		}
		result, err := tx.ExecContext(ctx, `
			UPDATE long_term_memories
			SET status = ?, version = version + 1, updated_at = ?
			WHERE id = ? AND tenant_id = ? AND user_id = ?`,
			domain.StatusExpired, now.Unix(), action.TargetMemory.ID, scope.TenantID, scope.UserID,
		)
		if err != nil {
			return err
		}
		if affected, _ := result.RowsAffected(); affected == 0 {
			return ErrMemoryNotFound
		}
		return nil
	case domain.OperationReview:
		if action.NewMemory != nil {
			action.NewMemory.Status = domain.StatusPendingReview
			return insertFormalMemory(ctx, tx, scope, action.NewMemory, now)
		}
		return nil
	case domain.OperationIgnore:
		return nil
	default:
		return fmt.Errorf("unsupported consolidation operation %q", action.Operation)
	}
}

func insertFormalMemory(ctx context.Context, tx *sql.Tx, scope domain.Scope, memory *domain.Memory, now time.Time) error {
	if memory.ID == "" {
		memory.ID = uuid.NewString()
	}
	if memory.Status == "" {
		memory.Status = domain.StatusActive
	}
	if memory.Version <= 0 {
		memory.Version = 1
	}
	if memory.Origin == "" {
		memory.Origin = domain.OriginAutomatic
	}
	memory.CreatedAt = now
	memory.UpdatedAt = now
	memory.TenantID = scope.TenantID
	memory.UserID = scope.UserID
	normalizeMemoryPartition(memory)
	sourceIDs, err := json.Marshal(memory.SourceMessageIDs)
	if err != nil {
		return err
	}
	evidence, err := json.Marshal(memory.Evidence)
	if err != nil {
		return err
	}
	var expires any
	if memory.ExpiresAt != nil {
		expires = memory.ExpiresAt.Unix()
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO long_term_memories (
			id, tenant_id, user_id, project_id, agent_id, session_id, scope, type,
			memory_key, origin, content, summary, importance, confidence, status, source_session_id,
			source_message_ids_json, evidence_json, content_hash, version, use_count,
			created_at, updated_at, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		memory.ID, memory.TenantID, memory.UserID, memory.ProjectID, memory.AgentID,
		memory.SessionID, memory.Scope, memory.Type, memory.Key, memory.Origin,
		memory.Content, memory.Summary,
		memory.Importance, memory.Confidence, memory.Status, memory.SourceSessionID,
		string(sourceIDs), string(evidence), memory.ContentHash, memory.Version,
		memory.UseCount, memory.CreatedAt.Unix(), memory.UpdatedAt.Unix(), expires,
	)
	return err
}

func updateFormalMemory(
	ctx context.Context,
	tx *sql.Tx,
	scope domain.Scope,
	id string,
	memory *domain.Memory,
	now time.Time,
) error {
	sourceIDs, err := json.Marshal(memory.SourceMessageIDs)
	if err != nil {
		return err
	}
	evidence, err := json.Marshal(memory.Evidence)
	if err != nil {
		return err
	}
	var expires any
	if memory.ExpiresAt != nil {
		expires = memory.ExpiresAt.Unix()
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE long_term_memories
		SET type = ?, memory_key = ?, origin = ?, content = ?, summary = ?,
			importance = ?, confidence = ?,
			source_session_id = ?, source_message_ids_json = ?, evidence_json = ?,
			content_hash = ?, version = version + 1, updated_at = ?, expires_at = ?
		WHERE id = ? AND tenant_id = ? AND user_id = ? AND status = ?`,
		memory.Type, memory.Key, memory.Origin, memory.Content, memory.Summary,
		memory.Importance, memory.Confidence,
		memory.SourceSessionID, string(sourceIDs), string(evidence), memory.ContentHash,
		now.Unix(), expires, id, scope.TenantID, scope.UserID, domain.StatusActive,
	)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrMemoryNotFound
	}
	memory.ID = id
	memory.Version++
	memory.UpdatedAt = now
	return nil
}

func insertMemoryAudit(
	ctx context.Context,
	tx *sql.Tx,
	scope domain.Scope,
	action domain.ConsolidationAction,
	model, idempotencyKey string,
	now time.Time,
) error {
	var targetID string
	var before, after []byte
	if action.TargetMemory != nil {
		targetID = action.TargetMemory.ID
		before, _ = json.Marshal(action.TargetMemory)
	}
	if action.NewMemory != nil {
		after, _ = json.Marshal(action.NewMemory)
		if targetID == "" {
			targetID = action.NewMemory.ID
		}
	}
	candidateIDs, _ := json.Marshal(action.CandidateIDs)
	auditScope := scope
	if action.TargetMemory != nil {
		auditScope = action.TargetMemory.ScopeKey()
	} else if action.NewMemory != nil {
		auditScope = action.NewMemory.ScopeKey()
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO memory_audit_events (
			id, tenant_id, user_id, project_id, agent_id, session_id, operation,
			target_memory_id, candidate_ids_json, before_json, after_json,
			reason, execution_model, idempotency_key, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		uuid.NewString(), auditScope.TenantID, auditScope.UserID, auditScope.ProjectID,
		auditScope.AgentID, auditScope.SessionID, action.Operation, targetID,
		string(candidateIDs), string(before), string(after), action.Reason,
		model, idempotencyKey, now.Unix(),
	)
	return err
}

func normalizeMemoryPartition(memory *domain.Memory) {
	scope := memory.ScopeKey()
	memory.ProjectID = scope.ProjectID
	memory.AgentID = scope.AgentID
	memory.SessionID = scope.SessionID
}
