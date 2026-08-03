package repository

import (
	"basic_agent/internal/memory/domain"
	"context"
	"encoding/json"
	"fmt"
	"time"
)

func (r *SQLiteRepository) CreateCandidates(ctx context.Context, candidates []domain.MemoryCandidate) error {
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

func (r *SQLiteRepository) ListPendingCandidates(ctx context.Context, scope domain.Scope, limit int) ([]domain.MemoryCandidate, error) {
	domain.NormalizeScopePartition(&scope)
	if err := scope.Validate(); err != nil {
		return nil, err
	}
	where, args := candidateScopeWhere(scope)
	if limit <= 0 || limit > 10000 {
		limit = 256
	}
	args = append(args, domain.TypeUserPreference, domain.CandidatePending, limit)
	rows, err := r.db.QueryContext(ctx, candidateSelectSQL+" WHERE "+where+
		" AND type = ? AND decision = ? ORDER BY created_at ASC LIMIT ?", args...)
	if err != nil {
		return nil, fmt.Errorf("list pending candidates: %w", err)
	}
	defer rows.Close()
	return scanCandidates(rows)
}

func (r *SQLiteRepository) PendingCandidateScopes(ctx context.Context, threshold, limit int) ([]domain.Scope, error) {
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
		LIMIT ?`, domain.CandidatePending, domain.ScopeUser, domain.TypeUserPreference, threshold, limit)
	if err != nil {
		return nil, fmt.Errorf("list candidate scopes: %w", err)
	}
	defer rows.Close()
	var scopes []domain.Scope
	for rows.Next() {
		var scope domain.Scope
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
	scope domain.Scope,
	actions []domain.ConsolidationAction,
	model string,
	idempotencyKey string,
) error {
	domain.NormalizeScopePartition(&scope)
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
		if action.Operation == domain.OperationExpire && action.TargetMemory != nil &&
			action.NewMemory == nil {
			after := *action.TargetMemory
			after.Status = domain.StatusExpired
			after.Version++
			after.UpdatedAt = now
			auditAction.NewMemory = &after
		}
		if err := insertMemoryAudit(ctx, tx, scope, auditAction, model,
			fmt.Sprintf("%s:%d", idempotencyKey, index), now); err != nil {
			return err
		}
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
			scopeWhere, scopeArgs := candidateScopeWhere(scope)
			queryArgs := []any{decision, action.Reason, now.Unix(), candidateID}
			queryArgs = append(queryArgs, scopeArgs...)
			queryArgs = append(queryArgs, domain.CandidatePending)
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
