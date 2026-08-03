package hitl

import (
	"context"
	"database/sql"

	"github.com/cloudwego/eino/adk"
)

// einoCheckPointStore 实现 Eino 的 core.CheckPointStore 接口（Get/Set）
// 和可选的 CheckPointDeleter 接口（Delete）。
// 复用已有的 hitl_checkpoints 表，进程重启后 Eino 中断状态不丢失。
type einoCheckPointStore struct {
	db *sql.DB
}

// NewEinoCheckPointStore 创建 Eino 框架使用的 CheckPointStore，底层复用
// hitl_checkpoints 表，使 Agent 的 interrupt/resume 状态可跨进程重启持久化。
func NewEinoCheckPointStore(db *sql.DB) adk.CheckPointStore {
	return &einoCheckPointStore{db: db}
}

func (s *einoCheckPointStore) Get(ctx context.Context, id string) ([]byte, bool, error) {
	var data []byte
	err := s.db.QueryRowContext(ctx,
		"SELECT state FROM hitl_checkpoints WHERE run_id = ?", id,
	).Scan(&data)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	return data, true, nil
}

func (s *einoCheckPointStore) Set(ctx context.Context, id string, data []byte) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO hitl_checkpoints (run_id, state) VALUES (?, ?)
		ON CONFLICT(run_id) DO UPDATE SET state = excluded.state
	`, id, data)
	return err
}

func (s *einoCheckPointStore) Delete(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM hitl_checkpoints WHERE run_id = ?", id)
	return err
}
