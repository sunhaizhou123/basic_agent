package auth

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// SQLiteSessionStore SQLite 版会话存储
type SQLiteSessionStore struct {
	db  *sql.DB
	ttl int64
}

// NewSQLiteSessionStore 创建 SQLite 版会话存储
func NewSQLiteSessionStore(db *sql.DB, ttl int64) *SQLiteSessionStore {
	if ttl <= 0 {
		ttl = 3600
	}
	return &SQLiteSessionStore{db: db, ttl: ttl}
}

func (s *SQLiteSessionStore) Create(ctx context.Context, userID string) (*Session, error) {
	if strings.TrimSpace(userID) == "" {
		return nil, ErrSessionInvalid
	}
	id, err := generateSessionID()
	if err != nil {
		return nil, fmt.Errorf("生成会话标识失败: %w", err)
	}
	now := time.Now().Unix()
	sess := &Session{
		ID:        id,
		UserID:    userID,
		CreatedAt: now,
		ExpiresAt: now + s.ttl,
	}
	_, err = s.db.ExecContext(ctx,
		"INSERT INTO sessions (id, user_id, created_at, expires_at) VALUES (?, ?, ?, ?)",
		sess.ID, sess.UserID, sess.CreatedAt, sess.ExpiresAt,
	)
	if err != nil {
		return nil, fmt.Errorf("创建会话失败: %w", err)
	}
	return sess, nil
}

func (s *SQLiteSessionStore) Get(ctx context.Context, sessionID string) (*Session, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, ErrSessionInvalid
	}
	var sess Session
	err := s.db.QueryRowContext(ctx,
		"SELECT id, user_id, created_at, expires_at FROM sessions WHERE id = ?",
		sessionID,
	).Scan(&sess.ID, &sess.UserID, &sess.CreatedAt, &sess.ExpiresAt)
	if err == sql.ErrNoRows {
		return nil, ErrSessionInvalid
	}
	if err != nil {
		return nil, fmt.Errorf("查询会话失败: %w", err)
	}
	// 检查过期
	if time.Now().Unix() >= sess.ExpiresAt {
		// 清理过期 session
		_, _ = s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", sessionID)
		return nil, ErrSessionInvalid
	}
	// 滑动续期：每次有效访问都延长过期时间
	newExpiresAt := time.Now().Unix() + s.ttl
	_, _ = s.db.ExecContext(ctx, "UPDATE sessions SET expires_at = ? WHERE id = ?", newExpiresAt, sessionID)
	sess.ExpiresAt = newExpiresAt
	return &sess, nil
}

func (s *SQLiteSessionStore) Delete(ctx context.Context, sessionID string) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM sessions WHERE id = ?", sessionID)
	return err
}
