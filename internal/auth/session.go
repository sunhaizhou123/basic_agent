package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"sync"
	"time"
)

// Session 会话结构
type Session struct {
	ID        string `json:"id"`
	UserID    string `json:"user_id"`
	CreatedAt int64  `json:"created_at"`
	ExpiresAt int64  `json:"expires_at"`
}

// SessionStore 会话存储抽象接口（必交付项）
type SessionStore interface {
	// Create 创建会话并返回
	Create(ctx context.Context, userID string) (*Session, error)
	// Get 获取会话
	Get(ctx context.Context, sessionID string) (*Session, error)
	// Delete 删除会话
	Delete(ctx context.Context, sessionID string) error
}

// InMemorySessionStore 内存版默认实现
type InMemorySessionStore struct {
	sessions sync.Map
	ttl      int64 // 会话TTL（秒）
}

// NewInMemorySessionStore 创建内存版会话存储
func NewInMemorySessionStore(ttl int64) *InMemorySessionStore {
	if ttl <= 0 {
		ttl = 3600
	}
	return &InMemorySessionStore{ttl: ttl}
}

func (s *InMemorySessionStore) Create(_ context.Context, userID string) (*Session, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrSessionInvalid
	}
	id, err := generateSessionID()
	if err != nil {
		return nil, err
	}
	now := time.Now().Unix()
	sess := &Session{
		ID:        id,
		UserID:    userID,
		CreatedAt: now,
		ExpiresAt: now + s.ttl,
	}
	s.sessions.Store(id, sess)
	copy := *sess
	return &copy, nil
}

func (s *InMemorySessionStore) Get(_ context.Context, sessionID string) (*Session, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, ErrSessionInvalid
	}
	v, ok := s.sessions.Load(sessionID)
	if !ok {
		return nil, ErrSessionInvalid
	}
	sess := v.(*Session)
	if time.Now().Unix() >= sess.ExpiresAt {
		s.sessions.Delete(sessionID)
		return nil, ErrSessionInvalid
	}
	copy := *sess
	return &copy, nil
}

func (s *InMemorySessionStore) Delete(_ context.Context, sessionID string) error {
	s.sessions.Delete(sessionID)
	return nil
}

func generateSessionID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
