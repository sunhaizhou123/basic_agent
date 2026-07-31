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
	for {
		v, ok := s.sessions.Load(sessionID)
		if !ok {
			return nil, ErrSessionInvalid
		}
		current := v.(*Session)
		now := time.Now().Unix()
		if now >= current.ExpiresAt {
			// 仅删除本次读取到的过期快照，避免误删并发替换的新值。
			if s.sessions.CompareAndDelete(sessionID, current) {
				return nil, ErrSessionInvalid
			}
			continue
		}

		// Session 快照一旦放入 sync.Map 就不再原地修改。滑动续期通过
		// CAS 发布新快照，既避免共享指针数据竞争，也与并发删除保持线性一致。
		renewed := *current
		renewed.ExpiresAt = now + s.ttl
		if !s.sessions.CompareAndSwap(sessionID, current, &renewed) {
			continue
		}

		result := renewed
		return &result, nil
	}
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
