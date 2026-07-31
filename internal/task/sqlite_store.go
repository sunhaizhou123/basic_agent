package task

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"sync/atomic"
	"time"
)

// SQLiteTaskStore implements TaskStore with SQLite persistence.
type SQLiteTaskStore struct {
	db          *sql.DB
	seq         atomic.Int64
	onCompleted func(context.Context, *Task)
}

// NewSQLiteTaskStore creates a SQLite-backed task store.
func NewSQLiteTaskStore(db *sql.DB) *SQLiteTaskStore {
	return &SQLiteTaskStore{db: db}
}

func (s *SQLiteTaskStore) SetCompletionHook(hook func(context.Context, *Task)) {
	s.onCompleted = hook
}

func (s *SQLiteTaskStore) Create(ctx context.Context, task *Task) error {
	if task.ID == "" {
		task.ID = fmt.Sprintf("task_%d", s.seq.Add(1))
	}
	now := time.Now().Unix()
	task.CreatedAt = now
	task.UpdatedAt = now
	if task.Status == "" {
		task.Status = "pending"
	}
	metadataJSON, err := json.Marshal(task.Metadata)
	if err != nil {
		return fmt.Errorf("序列化 metadata 失败: %w", err)
	}
	blockedByJSON, err := json.Marshal(task.BlockedBy)
	if err != nil {
		return fmt.Errorf("序列化 blocked_by 失败: %w", err)
	}
	blocksJSON, err := json.Marshal(task.Blocks)
	if err != nil {
		return fmt.Errorf("序列化 blocks 失败: %w", err)
	}
	_, err = s.db.ExecContext(ctx, `
		INSERT INTO tasks (id, subject, description, status, owner, active_form,
		                   metadata, blocked_by, blocks, created_at, updated_at, user_id)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, task.ID, task.Subject, task.Description, task.Status, task.Owner, task.ActiveForm,
		string(metadataJSON), string(blockedByJSON), string(blocksJSON),
		task.CreatedAt, task.UpdatedAt, task.UserID)
	if err != nil {
		return fmt.Errorf("创建任务失败: %w", err)
	}
	return nil
}

func (s *SQLiteTaskStore) Get(ctx context.Context, taskID string) (*Task, error) {
	var t Task
	var metadataJSON, blockedByJSON, blocksJSON string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, subject, description, status, owner, active_form,
		       metadata, blocked_by, blocks, created_at, updated_at, user_id
		FROM tasks WHERE id = ?
	`, taskID).Scan(&t.ID, &t.Subject, &t.Description, &t.Status, &t.Owner, &t.ActiveForm,
		&metadataJSON, &blockedByJSON, &blocksJSON, &t.CreatedAt, &t.UpdatedAt, &t.UserID)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("任务 %s 不存在", taskID)
	}
	if err != nil {
		return nil, fmt.Errorf("查询任务失败: %w", err)
	}
	if err := json.Unmarshal([]byte(metadataJSON), &t.Metadata); err != nil {
		t.Metadata = make(map[string]any)
	}
	if err := json.Unmarshal([]byte(blockedByJSON), &t.BlockedBy); err != nil {
		t.BlockedBy = nil
	}
	if err := json.Unmarshal([]byte(blocksJSON), &t.Blocks); err != nil {
		t.Blocks = nil
	}
	return &t, nil
}

func (s *SQLiteTaskStore) List(ctx context.Context, userID string) []*Task {
	query := `
		SELECT id, subject, description, status, owner, active_form,
		       metadata, blocked_by, blocks, created_at, updated_at, user_id
		FROM tasks`
	var rows *sql.Rows
	var err error
	if userID == "" {
		rows, err = s.db.QueryContext(ctx, query+" ORDER BY created_at DESC")
	} else {
		rows, err = s.db.QueryContext(ctx, query+" WHERE user_id = ? ORDER BY created_at DESC", userID)
	}
	if err != nil {
		return nil
	}
	defer rows.Close()
	return scanTaskRows(rows)
}

func (s *SQLiteTaskStore) Update(ctx context.Context, task *Task) error {
	var previousStatus string
	if err := s.db.QueryRowContext(ctx, "SELECT status FROM tasks WHERE id = ?", task.ID).Scan(&previousStatus); err != nil {
		if err == sql.ErrNoRows {
			return fmt.Errorf("任务 %s 不存在", task.ID)
		}
		return fmt.Errorf("query task status: %w", err)
	}
	now := time.Now().Unix()
	task.UpdatedAt = now
	metadataJSON, err := json.Marshal(task.Metadata)
	if err != nil {
		return fmt.Errorf("序列化 metadata 失败: %w", err)
	}
	blockedByJSON, err := json.Marshal(task.BlockedBy)
	if err != nil {
		return fmt.Errorf("序列化 blocked_by 失败: %w", err)
	}
	blocksJSON, err := json.Marshal(task.Blocks)
	if err != nil {
		return fmt.Errorf("序列化 blocks 失败: %w", err)
	}
	result, err := s.db.ExecContext(ctx, `
		UPDATE tasks SET subject = ?, description = ?, status = ?, owner = ?,
		                  active_form = ?, metadata = ?, blocked_by = ?, blocks = ?,
		                  updated_at = ?, user_id = ?
		WHERE id = ?
	`, task.Subject, task.Description, task.Status, task.Owner, task.ActiveForm,
		string(metadataJSON), string(blockedByJSON), string(blocksJSON),
		task.UpdatedAt, task.UserID, task.ID)
	if err != nil {
		return fmt.Errorf("更新任务失败: %w", err)
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return fmt.Errorf("任务 %s 不存在", task.ID)
	}
	if previousStatus != "completed" && task.Status == "completed" && s.onCompleted != nil {
		copy := *task
		copy.Metadata = cloneMetadata(task.Metadata)
		go s.onCompleted(context.WithoutCancel(ctx), &copy)
	}
	return nil
}

func cloneMetadata(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	output := make(map[string]any, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func (s *SQLiteTaskStore) Delete(ctx context.Context, taskID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM tasks WHERE id = ?", taskID)
	return err
}

func scanTaskRows(rows *sql.Rows) []*Task {
	var result []*Task
	for rows.Next() {
		var t Task
		var metadataJSON, blockedByJSON, blocksJSON string
		if err := rows.Scan(&t.ID, &t.Subject, &t.Description, &t.Status, &t.Owner, &t.ActiveForm,
			&metadataJSON, &blockedByJSON, &blocksJSON, &t.CreatedAt, &t.UpdatedAt, &t.UserID); err != nil {
			continue
		}
		if err := json.Unmarshal([]byte(metadataJSON), &t.Metadata); err != nil {
			t.Metadata = make(map[string]any)
		}
		if err := json.Unmarshal([]byte(blockedByJSON), &t.BlockedBy); err != nil {
			t.BlockedBy = nil
		}
		if err := json.Unmarshal([]byte(blocksJSON), &t.Blocks); err != nil {
			t.Blocks = nil
		}
		result = append(result, &t)
	}
	return result
}
