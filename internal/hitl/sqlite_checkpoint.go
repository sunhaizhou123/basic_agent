package hitl

import (
	"context"
	"database/sql"
	"fmt"
)

// SQLiteCheckpointStore SQLite 版 HITL 检查点存储
type SQLiteCheckpointStore struct {
	db *sql.DB
}

// NewSQLiteCheckpointStore 创建 SQLite 版 HITL 检查点存储
func NewSQLiteCheckpointStore(db *sql.DB) *SQLiteCheckpointStore {
	return &SQLiteCheckpointStore{db: db}
}

func (s *SQLiteCheckpointStore) Save(ctx context.Context, runID string, state []byte) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO hitl_checkpoints (run_id, state) VALUES (?, ?)
		ON CONFLICT(run_id) DO UPDATE SET state = excluded.state
	`, runID, state)
	if err != nil {
		return fmt.Errorf("保存 HITL 检查点失败: %w", err)
	}
	return nil
}

func (s *SQLiteCheckpointStore) Load(ctx context.Context, runID string) ([]byte, error) {
	var state []byte
	err := s.db.QueryRowContext(ctx,
		"SELECT state FROM hitl_checkpoints WHERE run_id = ?",
		runID,
	).Scan(&state)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("加载 HITL 检查点失败: %w", err)
	}
	return state, nil
}

func (s *SQLiteCheckpointStore) Delete(ctx context.Context, runID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM hitl_checkpoints WHERE run_id = ?", runID)
	return err
}
