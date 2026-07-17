package memory

import (
	"context"

	"github.com/cloudwego/eino/schema"
)

// Checkpoint 短期记忆——会话内状态快照
type Checkpoint struct {
	ThreadID  string            `json:"thread_id"`
	Messages  []*schema.Message `json:"messages"`
	State     map[string]any    `json:"state"`
	UpdatedAt int64             `json:"updated_at"`
}

// CheckpointStore 短期记忆接口（按 threadID 隔离，生命周期与会话绑定）
type CheckpointStore interface {
	Save(ctx context.Context, threadID string, checkpoint *Checkpoint) error
	Load(ctx context.Context, threadID string) (*Checkpoint, error)
	Delete(ctx context.Context, threadID string) error
}
