package cron

import (
	"context"
	"database/sql"
	"fmt"
	"sync/atomic"
	"time"
)

// SQLiteScheduler implements Scheduler with SQLite persistence.
type SQLiteScheduler struct {
	db  *sql.DB
	seq atomic.Int64
}

// NewSQLiteScheduler creates a SQLite-backed cron scheduler.
func NewSQLiteScheduler(db *sql.DB) *SQLiteScheduler {
	return &SQLiteScheduler{db: db}
}

func (s *SQLiteScheduler) Create(ctx context.Context, job *Job) (string, error) {
	if job.ID == "" {
		job.ID = fmt.Sprintf("cron_%d", s.seq.Add(1))
	}
	job.CreatedAt = time.Now().Unix()
	var recurring, durable int
	if job.Recurring {
		recurring = 1
	}
	if job.Durable {
		durable = 1
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO cron_jobs (id, cron, prompt, recurring, durable, user_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, job.ID, job.Cron, job.Prompt, recurring, durable, job.UserID, job.CreatedAt)
	if err != nil {
		return "", fmt.Errorf("创建定时任务失败: %w", err)
	}
	return job.ID, nil
}

func (s *SQLiteScheduler) Delete(ctx context.Context, jobID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM cron_jobs WHERE id = ?", jobID)
	return err
}

// DeleteForUser deletes a cron job only if it belongs to the specified user.
// This provides defense-in-depth against unauthorized deletion even if the
// caller forgets to verify ownership.
func (s *SQLiteScheduler) DeleteForUser(ctx context.Context, jobID, userID string) error {
	res, err := s.db.ExecContext(ctx, "DELETE FROM cron_jobs WHERE id = ? AND user_id = ?", jobID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return fmt.Errorf("定时任务 %s 不存在或不属于该用户", jobID)
	}
	return nil
}

func (s *SQLiteScheduler) List(ctx context.Context) []*Job {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, cron, prompt, recurring, durable, user_id, created_at
		FROM cron_jobs ORDER BY created_at DESC
	`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	return scanJobRows(rows)
}

func (s *SQLiteScheduler) Get(ctx context.Context, jobID string) (*Job, error) {
	var j Job
	var recurring, durable int
	err := s.db.QueryRowContext(ctx, `
		SELECT id, cron, prompt, recurring, durable, user_id, created_at
		FROM cron_jobs WHERE id = ?
	`, jobID).Scan(&j.ID, &j.Cron, &j.Prompt, &recurring, &durable, &j.UserID, &j.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("定时任务 %s 不存在", jobID)
	}
	if err != nil {
		return nil, fmt.Errorf("查询定时任务失败: %w", err)
	}
	j.Recurring = recurring != 0
	j.Durable = durable != 0
	return &j, nil
}

func (s *SQLiteScheduler) ListByUser(ctx context.Context, userID string) []*Job {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, cron, prompt, recurring, durable, user_id, created_at
		FROM cron_jobs WHERE user_id = ? ORDER BY created_at DESC
	`, userID)
	if err != nil {
		return nil
	}
	defer rows.Close()
	return scanJobRows(rows)
}

func scanJobRows(rows *sql.Rows) []*Job {
	var result []*Job
	for rows.Next() {
		var j Job
		var recurring, durable int
		if err := rows.Scan(&j.ID, &j.Cron, &j.Prompt, &recurring, &durable, &j.UserID, &j.CreatedAt); err != nil {
			continue
		}
		j.Recurring = recurring != 0
		j.Durable = durable != 0
		result = append(result, &j)
	}
	return result
}
