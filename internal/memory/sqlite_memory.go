package memory

import (
	"context"
	"database/sql"
	"fmt"
)

// SQLiteMemoryStore SQLite 版长期记忆实现
type SQLiteMemoryStore struct {
	db *sql.DB
}

// NewSQLiteMemoryStore 创建 SQLite 版长期记忆存储
func NewSQLiteMemoryStore(db *sql.DB) *SQLiteMemoryStore {
	return &SQLiteMemoryStore{db: db}
}

func (s *SQLiteMemoryStore) Put(ctx context.Context, userID string, key string, value string) error {
	if err := validateMemoryScope(userID, key, true); err != nil {
		return err
	}
	if err := validateMemoryValue(value); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO memories (user_id, key, value) VALUES (?, ?, ?)
		ON CONFLICT(user_id, key) DO UPDATE SET value = excluded.value
	`, userID, key, value)
	if err != nil {
		return fmt.Errorf("保存记忆失败: %w", err)
	}
	return nil
}

func (s *SQLiteMemoryStore) Get(ctx context.Context, userID string, key string) (string, error) {
	if err := validateMemoryScope(userID, key, true); err != nil {
		return "", err
	}
	var value string
	err := s.db.QueryRowContext(ctx,
		"SELECT value FROM memories WHERE user_id = ? AND key = ?",
		userID, key,
	).Scan(&value)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("查询记忆失败: %w", err)
	}
	return value, nil
}

func (s *SQLiteMemoryStore) List(ctx context.Context, userID string) (map[string]string, error) {
	if err := validateMemoryScope(userID, "", false); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx,
		"SELECT key, value FROM memories WHERE user_id = ?",
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("查询记忆列表失败: %w", err)
	}
	defer rows.Close()

	result := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, fmt.Errorf("读取记忆列表失败: %w", err)
		}
		result[k] = v
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("遍历记忆列表失败: %w", err)
	}
	return result, nil
}

func (s *SQLiteMemoryStore) Delete(ctx context.Context, userID string, key string) error {
	if err := validateMemoryScope(userID, key, true); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx,
		"DELETE FROM memories WHERE user_id = ? AND key = ?",
		userID, key,
	)
	return err
}
