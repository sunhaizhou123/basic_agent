package hitl

import (
	"context"
)

// CheckpointStore 状态持久化抽象接口（必交付项）
// 按 runID 存取，存储序列化后的状态字节，与业务结构解耦
type CheckpointStore interface {
	// Save 保存状态快照
	Save(ctx context.Context, runID string, state []byte) error
	// Load 加载状态快照
	Load(ctx context.Context, runID string) ([]byte, error)
	// Delete 删除状态快照
	Delete(ctx context.Context, runID string) error
}
