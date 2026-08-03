package auth

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"strings"
)

// SQLiteUserStore SQLite 版用户存储
type SQLiteUserStore struct {
	db *sql.DB
}

// NewSQLiteUserStore 创建 SQLite 版用户存储。默认在空表时插入预置演示用户
// （admin/admin123, visitor/visitor123）。生产环境设置 DISABLE_SEED_USERS=1
// 可禁止此行为。
func NewSQLiteUserStore(db *sql.DB) *SQLiteUserStore {
	s := &SQLiteUserStore{db: db}
	s.seedDefaults()
	return s
}

// seedDefaults 若 users 表为空则插入预置用户。生产环境设置
// DISABLE_SEED_USERS=1 可禁止此行为，避免默认凭据风险。
func (s *SQLiteUserStore) seedDefaults() {
	if os.Getenv("DISABLE_SEED_USERS") == "1" {
		return
	}
	var count int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		// Table may not exist yet if migrations haven't run; nothing to seed
		return
	}
	if count > 0 {
		return
	}
	adminHash, err := HashPassword("admin123")
	if err != nil {
		return // Cannot seed without valid hashes
	}
	visitorHash, err := HashPassword("visitor123")
	if err != nil {
		return
	}
	defaults := []*User{
		{TenantID: "default", ID: "1", Name: "admin", Password: adminHash, Role: "admin"},
		{TenantID: "default", ID: "2", Name: "visitor", Password: visitorHash, Role: "visitor"},
	}
	for _, u := range defaults {
		if _, err := s.db.Exec(
			"INSERT OR IGNORE INTO users (id, name, password, role, tenant_id) VALUES (?, ?, ?, ?, ?)",
			u.ID, u.Name, u.Password, u.Role, u.TenantID,
		); err != nil {
			return
		}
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

func (s *SQLiteUserStore) GetByID(ctx context.Context, id string) (*User, error) {
	var u User
	err := s.db.QueryRowContext(ctx,
		"SELECT tenant_id, id, name, password, role FROM users WHERE id = ?",
		id,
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
	if strings.TrimSpace(user.ID) == "" || strings.TrimSpace(user.Name) == "" || user.Password == "" {
		return &AuthError{Message: "user id, name and password are required"}
	}
	if err := validateRole(user.Role); err != nil {
		return err
	}
	if user.TenantID == "" {
		user.TenantID = "default"
	}
	// Rely on the UNIQUE(name) constraint instead of a separate SELECT COUNT
	// check, which was racy (TOCTOU between the check and the INSERT). The
	// transaction makes the duplicate-name detection atomic.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("创建用户失败: %w", err)
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx,
		"INSERT INTO users (id, name, password, role, tenant_id) VALUES (?, ?, ?, ?, ?)",
		user.ID, user.Name, user.Password, user.Role, user.TenantID,
	)
	if err != nil {
		if isUniqueConstraintError(err) {
			return &AuthError{Message: "用户已存在"}
		}
		return fmt.Errorf("创建用户失败: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("创建用户失败: %w", err)
	}
	return nil
}

// isUniqueConstraintError reports whether err is a SQLite UNIQUE constraint
// violation. modernc.org/sqlite surfaces these as errors whose message
// contains "UNIQUE constraint". This lets us detect duplicate-name inserts
// atomically instead of relying on a racy SELECT COUNT check.
func isUniqueConstraintError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "UNIQUE constraint") ||
		strings.Contains(msg, "constraint failed: UNIQUE")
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
