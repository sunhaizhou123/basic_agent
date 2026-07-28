package hitl

import (
	"context"
	"sync"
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

// InMemoryCheckpointStore 内存版默认实现
type InMemoryCheckpointStore struct {
	data sync.Map // key: runID, value: []byte
}

// NewInMemoryCheckpointStore 创建内存版 HITL 检查点存储
func NewInMemoryCheckpointStore() *InMemoryCheckpointStore {
	return &InMemoryCheckpointStore{}
}

func (s *InMemoryCheckpointStore) Save(_ context.Context, runID string, state []byte) error {
	s.data.Store(runID, append([]byte(nil), state...))
	return nil
}

func (s *InMemoryCheckpointStore) Load(_ context.Context, runID string) ([]byte, error) {
	v, ok := s.data.Load(runID)
	if !ok {
		return nil, nil
	}
	return append([]byte(nil), v.([]byte)...), nil
}

func (s *InMemoryCheckpointStore) Delete(_ context.Context, runID string) error {
	s.data.Delete(runID)
	return nil
}
