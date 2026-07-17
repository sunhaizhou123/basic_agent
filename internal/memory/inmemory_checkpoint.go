package memory

import (
	"context"
	"sync"
	"time"

	"github.com/cloudwego/eino/schema"
)

// InMemoryCheckpointStore 内存版短期记忆实现
type InMemoryCheckpointStore struct {
	data sync.Map // key: threadID, value: *Checkpoint
}

// NewInMemoryCheckpointStore 创建内存版短期记忆存储
func NewInMemoryCheckpointStore() *InMemoryCheckpointStore {
	return &InMemoryCheckpointStore{}
}

func (s *InMemoryCheckpointStore) Save(_ context.Context, threadID string, cp *Checkpoint) error {
	cp.UpdatedAt = time.Now().Unix()
	cp.ThreadID = threadID
	s.data.Store(threadID, cp)
	return nil
}

func (s *InMemoryCheckpointStore) Load(_ context.Context, threadID string) (*Checkpoint, error) {
	v, ok := s.data.Load(threadID)
	if !ok {
		// 返回空快照，不报错
		return &Checkpoint{
			ThreadID: threadID,
			Messages: []*schema.Message{},
			State:    map[string]any{},
		}, nil
	}
	return v.(*Checkpoint), nil
}

func (s *InMemoryCheckpointStore) Delete(_ context.Context, threadID string) error {
	s.data.Delete(threadID)
	return nil
}
