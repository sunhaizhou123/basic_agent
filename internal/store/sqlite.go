// Package store 提供 SQLite 数据库初始化与表结构管理
package store

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

// InitDB 初始化 SQLite 数据库，创建目录和表
// dbPath 为数据库文件路径，如 "./data/agent.db"
func InitDB(dbPath string) (*sql.DB, error) {
	// 确保目录存在
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("创建数据库目录失败: %w", err)
	}

	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("打开数据库失败: %w", err)
	}

	// SQLite 推荐：启用 WAL 模式 + 外键约束
	pragmas := []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA foreign_keys=ON",
		"PRAGMA busy_timeout=5000",
	}
	for _, p := range pragmas {
		if _, err := db.Exec(p); err != nil {
			return nil, fmt.Errorf("设置 pragma 失败 (%s): %w", p, err)
		}
	}

	if err := createTables(db); err != nil {
		return nil, fmt.Errorf("建表失败: %w", err)
	}

	return db, nil
}

func createTables(db *sql.DB) error {
	if err := createAllTables(db); err != nil {
		return err
	}
	return migrateApprovalsTable(db)
}

func createAllTables(db *sql.DB) error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id       TEXT PRIMARY KEY,
			name     TEXT UNIQUE NOT NULL,
			password TEXT NOT NULL,
			role     TEXT NOT NULL DEFAULT 'visitor'
		)`,
		`CREATE TABLE IF NOT EXISTS sessions (
			id         TEXT PRIMARY KEY,
			user_id    TEXT NOT NULL,
			created_at INTEGER NOT NULL,
			expires_at INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS threads (
			id              TEXT PRIMARY KEY,
			user_id         TEXT NOT NULL,
			title           TEXT NOT NULL DEFAULT '新对话',
			pinned          INTEGER NOT NULL DEFAULT 0,
			checkpoint_json TEXT,
			created_at      INTEGER NOT NULL,
			updated_at      INTEGER NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS memories (
			user_id TEXT NOT NULL,
			key     TEXT NOT NULL,
			value   TEXT NOT NULL,
			PRIMARY KEY (user_id, key)
		)`,
		`CREATE TABLE IF NOT EXISTS approvals (
			approval_id     TEXT PRIMARY KEY,
			run_id          TEXT NOT NULL DEFAULT '',
			user_id         TEXT NOT NULL DEFAULT '',
			question        TEXT,
			tool_name       TEXT,
			tool_args       TEXT,
			status          TEXT NOT NULL DEFAULT 'pending',
			reason          TEXT,
			created_at      INTEGER NOT NULL,
			payload_json    TEXT NOT NULL DEFAULT '',
			capability_hash TEXT NOT NULL DEFAULT '',
			expires_at      INTEGER NOT NULL DEFAULT 0,
			updated_at      INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS tasks (
			id          TEXT PRIMARY KEY,
			subject     TEXT NOT NULL DEFAULT '',
			description TEXT NOT NULL DEFAULT '',
			status      TEXT NOT NULL DEFAULT 'pending',
			owner       TEXT NOT NULL DEFAULT '',
			active_form TEXT NOT NULL DEFAULT '',
			metadata    TEXT NOT NULL DEFAULT '{}',
			blocked_by  TEXT NOT NULL DEFAULT '[]',
			blocks      TEXT NOT NULL DEFAULT '[]',
			created_at  INTEGER NOT NULL DEFAULT 0,
			updated_at  INTEGER NOT NULL DEFAULT 0,
			user_id     TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS cron_jobs (
			id         TEXT PRIMARY KEY,
			cron       TEXT NOT NULL DEFAULT '',
			prompt     TEXT NOT NULL DEFAULT '',
			recurring  INTEGER NOT NULL DEFAULT 0,
			durable    INTEGER NOT NULL DEFAULT 0,
			user_id    TEXT NOT NULL DEFAULT '',
			created_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS hitl_checkpoints (
			run_id TEXT PRIMARY KEY,
			state  BLOB NOT NULL
		)`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			return err
		}
	}
	return nil
}

// migrateApprovalsTable 修复旧版 approvals 表缺少 PRIMARY KEY 的问题。
// approval_id 必须是 PRIMARY KEY，否则 ON CONFLICT(approval_id) 会失败。
func migrateApprovalsTable(db *sql.DB) error {
	// 检查表是否已存在
	var tableName string
	err := db.QueryRow(`SELECT name FROM sqlite_master WHERE type='table' AND name='approvals'`).Scan(&tableName)
	if err != nil || tableName == "" {
		return nil // 表不存在，CREATE TABLE IF NOT EXISTS 会处理
	}

	// 检查 approval_id 是否是主键
	rows, err := db.Query(`PRAGMA table_info(approvals)`)
	if err != nil {
		return nil
	}
	defer rows.Close()

	var pkOk bool
	for rows.Next() {
		var cid int
		var name, colType string
		var notNull, pk int
		var dfltValue *string
		if err := rows.Scan(&cid, &name, &colType, &notNull, &dfltValue, &pk); err != nil {
			continue
		}
		if name == "approval_id" && pk == 1 {
			pkOk = true
			break
		}
	}
	if pkOk {
		return nil // 已经是主键，无需迁移
	}

	// 需要重建表：创建新表 → 复制数据 → 删除旧表 → 重命名
	_, err = db.Exec(`
		CREATE TABLE IF NOT EXISTS approvals_new (
			approval_id     TEXT PRIMARY KEY,
			run_id          TEXT NOT NULL DEFAULT '',
			user_id         TEXT NOT NULL DEFAULT '',
			question        TEXT,
			tool_name       TEXT,
			tool_args       TEXT,
			status          TEXT NOT NULL DEFAULT 'pending',
			reason          TEXT,
			created_at      INTEGER NOT NULL,
			payload_json    TEXT NOT NULL DEFAULT '',
			capability_hash TEXT NOT NULL DEFAULT '',
			expires_at      INTEGER NOT NULL DEFAULT 0,
			updated_at      INTEGER NOT NULL DEFAULT 0
		)
	`)
	if err != nil {
		return fmt.Errorf("创建新 approvals 表失败: %w", err)
	}

	_, _ = db.Exec(`INSERT OR IGNORE INTO approvals_new SELECT * FROM approvals`)
	_, _ = db.Exec(`DROP TABLE approvals`)
	_, err = db.Exec(`ALTER TABLE approvals_new RENAME TO approvals`)
	if err != nil {
		return fmt.Errorf("重命名 approvals 表失败: %w", err)
	}

	return nil
}
