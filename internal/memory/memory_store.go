package memory

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	maxMemoryKeyBytes   = 256
	maxMemoryValueBytes = 64 * 1024
)

var ErrInvalidMemoryScope = errors.New("memory user scope and key are required")

func validateMemoryScope(userID, key string, requireKey bool) error {
	if strings.TrimSpace(userID) == "" || (requireKey && strings.TrimSpace(key) == "") {
		return ErrInvalidMemoryScope
	}
	if len(key) > maxMemoryKeyBytes {
		return fmt.Errorf("memory key exceeds size limit")
	}
	return nil
}

func validateMemoryValue(value string) error {
	if len(value) > maxMemoryValueBytes {
		return fmt.Errorf("memory value exceeds size limit")
	}
	return nil
}

// MemoryStore 长期记忆接口（按 userId 隔离，跨会话持久化）
type MemoryStore interface {
	Put(ctx context.Context, userID string, key string, value string) error
	Get(ctx context.Context, userID string, key string) (string, error)
	List(ctx context.Context, userID string) (map[string]string, error)
	Delete(ctx context.Context, userID string, key string) error
}
