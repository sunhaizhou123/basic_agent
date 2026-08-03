package repository

import (
	"basic_agent/internal/memory/domain"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (r *SQLiteRepository) EnqueueJob(ctx context.Context, job domain.Job) (bool, error) {
	if err := job.Scope.Validate(); err != nil {
		return false, err
	}
	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	if job.Status == "" {
		job.Status = domain.JobPending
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
) ([]domain.Job, error) {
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
		domain.JobPending, domain.JobFailed, domain.JobRunning, now.Unix(),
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
	var jobs []domain.Job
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
			domain.JobRunning, workerID, lockedUntil.Unix(), now.Unix(),
			id, domain.JobPending, domain.JobFailed, domain.JobRunning, now.Unix(), now.Unix(),
			domain.JobRunning, now.Unix(), domain.JobExtract, domain.JobConsolidate, domain.JobCleanup,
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
		domain.JobCompleted, completedAt.Unix(), completedAt.Unix(), jobID, domain.JobRunning, workerID,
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
		// 按 UTF-8 rune 边界截断，避免在多字节字符中间切割
		safeMessage = string([]rune(safeMessage)[:min(len([]rune(safeMessage)), 80)])
	}
	result, err := r.db.ExecContext(ctx, `
		UPDATE memory_jobs
		SET status = ?, locked_by = '', locked_until = NULL,
			run_after = ?, updated_at = ?, error_code = ?, error_message = ?
		WHERE id = ? AND status = ? AND locked_by = ?`,
		domain.JobFailed, retryAt.Unix(), time.Now().Unix(), errorCode, safeMessage,
		jobID, domain.JobRunning, workerID,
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
