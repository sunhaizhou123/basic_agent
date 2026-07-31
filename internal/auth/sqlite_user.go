package auth

import (
	"context"
	"database/sql"
	"fmt"
)

// SQLiteUserStore SQLite 版用户存储
type SQLiteUserStore struct {
	db *sql.DB
}

// NewSQLiteUserStore 创建 SQLite 版用户存储，含预置演示用户
func NewSQLiteUserStore(db *sql.DB) *SQLiteUserStore {
	s := &SQLiteUserStore{db: db}
	s.seedDefaults()
	return s
}

// seedDefaults 若 users 表为空则插入预置用户（密码已哈希）
func (s *SQLiteUserStore) seedDefaults() {
	var count int
	_ = s.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count)
	if count > 0 {
		return
	}
	// 预置演示用户（密码使用 bcrypt 哈希）
	adminHash, _ := HashPassword("admin123")
	visitorHash, _ := HashPassword("visitor123")
	defaults := []*User{
		{TenantID: "default", ID: "1", Name: "admin", Password: adminHash, Role: "admin"},
		{TenantID: "default", ID: "2", Name: "visitor", Password: visitorHash, Role: "visitor"},
	}
	for _, u := range defaults {
		_, _ = s.db.Exec(
			"INSERT OR IGNORE INTO users (id, name, password, role, tenant_id) VALUES (?, ?, ?, ?, ?)",
			u.ID, u.Name, u.Password, u.Role, u.TenantID,
		)
	}
}

func (s *SQLiteUserStore) GetByName(ctx context.Context, name string) (*User, error) {
	var u User
	err := s.db.QueryRowContext(ctx,
		"SELECT tenant_id, id, name, password, role FROM users WHERE name = ?",
		name,
	).Scan(&u.TenantID, &u.ID, &u.Name, &u.Password, &u.Role)
	if err == sql.ErrNoRows {
		return nil, &AuthError{Message: "用户不存在"}
	}
	if err != nil {
		return nil, fmt.Errorf("查询用户失败: %w", err)
	}
	return &u, nil
}

func (s *SQLiteUserStore) List(ctx context.Context) []*User {
	rows, err := s.db.QueryContext(ctx, "SELECT tenant_id, id, name, password, role FROM users")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var result []*User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.TenantID, &u.ID, &u.Name, &u.Password, &u.Role); err == nil {
			result = append(result, &u)
		}
	}
	return result
}

func (s *SQLiteUserStore) Create(ctx context.Context, user *User) error {
	if user == nil {
		return &AuthError{Message: "user is required"}
	}
	if err := validateRole(user.Role); err != nil {
		return err
	}
	if user.TenantID == "" {
		user.TenantID = "default"
	}
	_, err := s.db.ExecContext(ctx,
		"INSERT INTO users (id, name, password, role, tenant_id) VALUES (?, ?, ?, ?, ?)",
		user.ID, user.Name, user.Password, user.Role, user.TenantID,
	)
	if err != nil {
		return fmt.Errorf("创建用户失败: %w", err)
	}
	return nil
}

func (s *SQLiteUserStore) UpdateRole(ctx context.Context, userID string, role string) error {
	if err := validateRole(role); err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx,
		"UPDATE users SET role = ? WHERE id = ?",
		role, userID,
	)
	if err != nil {
		return fmt.Errorf("更新角色失败: %w", err)
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return &AuthError{Message: "用户不存在"}
	}
	return nil
}
