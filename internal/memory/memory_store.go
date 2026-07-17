package memory

import "context"

// MemoryStore 长期记忆接口（按 userId 隔离，跨会话持久化）
type MemoryStore interface {
	Put(ctx context.Context, userID string, key string, value string) error
	Get(ctx context.Context, userID string, key string) (string, error)
	List(ctx context.Context, userID string) (map[string]string, error)
	Delete(ctx context.Context, userID string, key string) error
}
