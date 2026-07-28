package memory

import (
	"context"
	"sync"
)

// InMemoryMemoryStore 内存版长期记忆实现
type InMemoryMemoryStore struct {
	data sync.Map // key: userID, value: *sync.Map (key→value)
}

// NewInMemoryMemoryStore 创建内存版长期记忆存储
func NewInMemoryMemoryStore() *InMemoryMemoryStore {
	return &InMemoryMemoryStore{}
}

func (s *InMemoryMemoryStore) Put(_ context.Context, userID string, key string, value string) error {
	if err := validateMemoryScope(userID, key, true); err != nil {
		return err
	}
	if err := validateMemoryValue(value); err != nil {
		return err
	}
	v, _ := s.data.LoadOrStore(userID, &sync.Map{})
	m := v.(*sync.Map)
	m.Store(key, value)
	return nil
}

func (s *InMemoryMemoryStore) Get(_ context.Context, userID string, key string) (string, error) {
	if err := validateMemoryScope(userID, key, true); err != nil {
		return "", err
	}
	v, ok := s.data.Load(userID)
	if !ok {
		return "", nil
	}
	m := v.(*sync.Map)
	val, ok := m.Load(key)
	if !ok {
		return "", nil
	}
	return val.(string), nil
}

func (s *InMemoryMemoryStore) List(_ context.Context, userID string) (map[string]string, error) {
	if err := validateMemoryScope(userID, "", false); err != nil {
		return nil, err
	}
	v, ok := s.data.Load(userID)
	if !ok {
		return map[string]string{}, nil
	}
	m := v.(*sync.Map)
	result := map[string]string{}
	m.Range(func(k, v any) bool {
		result[k.(string)] = v.(string)
		return true
	})
	return result, nil
}

func (s *InMemoryMemoryStore) Delete(_ context.Context, userID string, key string) error {
	if err := validateMemoryScope(userID, key, true); err != nil {
		return err
	}
	v, ok := s.data.Load(userID)
	if !ok {
		return nil
	}
	m := v.(*sync.Map)
	m.Delete(key)
	return nil
}
