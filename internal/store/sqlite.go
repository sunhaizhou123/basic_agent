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
	if err := migrateApprovalsTable(db); err != nil {
		return err
	}
	return applySchemaMigrations(db)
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
		`CREATE TABLE IF NOT EXISTS background_tasks (
			id         TEXT PRIMARY KEY,
			command    TEXT NOT NULL,
			status     TEXT NOT NULL DEFAULT 'running',
			output     TEXT NOT NULL DEFAULT '',
			work_dir   TEXT NOT NULL DEFAULT '',
			user_id    TEXT NOT NULL DEFAULT '',
			started_at INTEGER NOT NULL,
			updated_at INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE INDEX IF NOT EXISTS idx_bg_tasks_user ON background_tasks(user_id, started_at DESC)`,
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
	// 整个迁移放在一个事务中，防止 DROP TABLE 后崩溃导致审批数据全部丢失。
	tx, err := db.Begin()
	if err != nil {
		return fmt.Errorf("开始 approvals 迁移事务失败: %w", err)
	}
	defer tx.Rollback()

	_, err = tx.Exec(`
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

	// 使用显式列名而非 SELECT *，防止列数/顺序不匹配导致静默数据错位
	_, err = tx.Exec(`INSERT OR IGNORE INTO approvals_new
		(approval_id, run_id, user_id, question, tool_name, tool_args, status, reason, created_at, payload_json, capability_hash, expires_at, updated_at)
		SELECT approval_id, run_id, user_id, question, tool_name, tool_args, status, reason, created_at, payload_json, capability_hash, expires_at, updated_at
		FROM approvals`)
	if err != nil {
		return fmt.Errorf("复制 approvals 数据失败: %w", err)
	}

	_, err = tx.Exec(`DROP TABLE approvals`)
	if err != nil {
		return fmt.Errorf("删除旧 approvals 表失败: %w", err)
	}

	_, err = tx.Exec(`ALTER TABLE approvals_new RENAME TO approvals`)
	if err != nil {
		return fmt.Errorf("重命名 approvals 表失败: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return fmt.Errorf("提交 approvals 迁移事务失败: %w", err)
	}

	return nil
}
