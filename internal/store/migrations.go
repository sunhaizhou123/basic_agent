package store

import (
	"database/sql"
	"fmt"
	"time"
)

type schemaMigration struct {
	version int
	name    string
	apply   func(*sql.Tx) error
}

func applySchemaMigrations(db *sql.DB) error {
	if _, err := db.Exec(`
		CREATE TABLE IF NOT EXISTS schema_migrations (
			version    INTEGER PRIMARY KEY,
			name       TEXT NOT NULL,
			applied_at INTEGER NOT NULL
		)`); err != nil {
		return fmt.Errorf("create schema_migrations: %w", err)
	}

	migrations := []schemaMigration{
		{version: 1, name: "long_term_memory_subsystem", apply: migrateLongTermMemory},
		{version: 2, name: "unify_legacy_memory", apply: migrateLegacyMemory},
	}
	for _, migration := range migrations {
		var applied int
		err := db.QueryRow("SELECT COUNT(*) FROM schema_migrations WHERE version = ?", migration.version).Scan(&applied)
		if err != nil {
			return fmt.Errorf("check migration %d: %w", migration.version, err)
		}
		if applied > 0 {
			continue
		}

		tx, err := db.Begin()
		if err != nil {
			return fmt.Errorf("begin migration %d: %w", migration.version, err)
		}
		if err := migration.apply(tx); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %d (%s): %w", migration.version, migration.name, err)
		}
		if _, err := tx.Exec(
			"INSERT INTO schema_migrations (version, name, applied_at) VALUES (?, ?, ?)",
			migration.version, migration.name, time.Now().Unix(),
		); err != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %d: %w", migration.version, err)
		}
		if err := tx.Commit(); err != nil {
			return fmt.Errorf("commit migration %d: %w", migration.version, err)
		}
	}
	return nil
}

func migrateLongTermMemory(tx *sql.Tx) error {
	if err := addColumnIfMissing(tx, "users", "tenant_id", "TEXT NOT NULL DEFAULT 'default'"); err != nil {
		return err
	}
	if err := addColumnIfMissing(tx, "threads", "archived", "INTEGER NOT NULL DEFAULT 0"); err != nil {
		return err
	}

	statements := []string{
		`CREATE TABLE IF NOT EXISTS long_term_memories (
			id                      TEXT PRIMARY KEY,
			tenant_id               TEXT NOT NULL,
			user_id                 TEXT NOT NULL,
			project_id              TEXT NOT NULL DEFAULT '',
			agent_id                TEXT NOT NULL DEFAULT '',
			session_id              TEXT NOT NULL DEFAULT '',
			scope                   TEXT NOT NULL,
			type                    TEXT NOT NULL,
			memory_key              TEXT NOT NULL DEFAULT '',
			origin                  TEXT NOT NULL DEFAULT 'automatic',
			content                 TEXT NOT NULL,
			summary                 TEXT NOT NULL DEFAULT '',
			importance              REAL NOT NULL,
			confidence              REAL NOT NULL,
			status                  TEXT NOT NULL,
			source_session_id       TEXT NOT NULL DEFAULT '',
			source_message_ids_json TEXT NOT NULL DEFAULT '[]',
			evidence_json           TEXT NOT NULL DEFAULT '[]',
			content_hash            TEXT NOT NULL,
			version                 INTEGER NOT NULL DEFAULT 1,
			use_count               INTEGER NOT NULL DEFAULT 0,
			last_used_at            INTEGER,
			created_at              INTEGER NOT NULL,
			updated_at              INTEGER NOT NULL,
			expires_at              INTEGER,
			superseded_by           TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_ltm_owner_status
			ON long_term_memories(tenant_id, user_id, status, expires_at)`,
		`CREATE INDEX IF NOT EXISTS idx_ltm_scope
			ON long_term_memories(tenant_id, user_id, project_id, agent_id, session_id, scope, status)`,
		`CREATE INDEX IF NOT EXISTS idx_ltm_hash
			ON long_term_memories(tenant_id, user_id, content_hash, status)`,
		`CREATE TABLE IF NOT EXISTS memory_candidates (
			id                TEXT PRIMARY KEY,
			tenant_id         TEXT NOT NULL,
			user_id           TEXT NOT NULL,
			project_id        TEXT NOT NULL DEFAULT '',
			agent_id          TEXT NOT NULL DEFAULT '',
			source_session_id TEXT NOT NULL,
			content           TEXT NOT NULL,
			type              TEXT NOT NULL,
			scope             TEXT NOT NULL,
			importance        REAL NOT NULL,
			confidence        REAL NOT NULL,
			evidence_json     TEXT NOT NULL DEFAULT '[]',
			decision          TEXT NOT NULL,
			reason            TEXT NOT NULL DEFAULT '',
			content_hash      TEXT NOT NULL,
			explicit          INTEGER NOT NULL DEFAULT 0,
			idempotency_key   TEXT NOT NULL UNIQUE,
			created_at        INTEGER NOT NULL,
			processed_at      INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_candidates_pending
			ON memory_candidates(tenant_id, user_id, project_id, agent_id, scope, decision, created_at)`,
		`CREATE TABLE IF NOT EXISTS memory_settings (
			tenant_id         TEXT NOT NULL,
			user_id           TEXT NOT NULL,
			enabled           INTEGER NOT NULL,
			use_memories      INTEGER NOT NULL,
			generate_memories INTEGER NOT NULL,
			updated_at        INTEGER NOT NULL,
			PRIMARY KEY (tenant_id, user_id)
		)`,
		`CREATE TABLE IF NOT EXISTS memory_sessions (
			tenant_id         TEXT NOT NULL,
			user_id           TEXT NOT NULL,
			project_id        TEXT NOT NULL DEFAULT '',
			agent_id          TEXT NOT NULL DEFAULT '',
			session_id        TEXT NOT NULL,
			use_memories      INTEGER NOT NULL,
			generate_memories INTEGER NOT NULL,
			external_context  INTEGER NOT NULL DEFAULT 0,
			active            INTEGER NOT NULL DEFAULT 0,
			subagent          INTEGER NOT NULL DEFAULT 0,
			ephemeral         INTEGER NOT NULL DEFAULT 0,
			test_session      INTEGER NOT NULL DEFAULT 0,
			health_check      INTEGER NOT NULL DEFAULT 0,
			anonymous         INTEGER NOT NULL DEFAULT 0,
			archived          INTEGER NOT NULL DEFAULT 0,
			created_at        INTEGER NOT NULL,
			last_activity_at  INTEGER NOT NULL,
			last_extracted_at INTEGER,
			PRIMARY KEY (tenant_id, user_id, session_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_sessions_idle
			ON memory_sessions(active, generate_memories, last_activity_at, last_extracted_at)`,
		`CREATE TABLE IF NOT EXISTS memory_jobs (
			id              TEXT PRIMARY KEY,
			type            TEXT NOT NULL,
			tenant_id       TEXT NOT NULL,
			user_id         TEXT NOT NULL,
			project_id      TEXT NOT NULL DEFAULT '',
			agent_id        TEXT NOT NULL DEFAULT '',
			session_id      TEXT NOT NULL DEFAULT '',
			scope           TEXT NOT NULL DEFAULT '',
			status          TEXT NOT NULL,
			payload_json    TEXT NOT NULL DEFAULT '{}',
			idempotency_key TEXT NOT NULL UNIQUE,
			attempts        INTEGER NOT NULL DEFAULT 0,
			max_attempts    INTEGER NOT NULL DEFAULT 3,
			run_after       INTEGER NOT NULL,
			locked_by       TEXT NOT NULL DEFAULT '',
			locked_until    INTEGER,
			error_code      TEXT NOT NULL DEFAULT '',
			error_message   TEXT NOT NULL DEFAULT '',
			created_at      INTEGER NOT NULL,
			updated_at      INTEGER NOT NULL,
			completed_at    INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_memory_jobs_lease
			ON memory_jobs(status, run_after, locked_until, created_at)`,
		`CREATE TABLE IF NOT EXISTS memory_audit_events (
			id                TEXT PRIMARY KEY,
			tenant_id         TEXT NOT NULL,
			user_id           TEXT NOT NULL,
			project_id        TEXT NOT NULL DEFAULT '',
			agent_id          TEXT NOT NULL DEFAULT '',
			session_id        TEXT NOT NULL DEFAULT '',
			operation         TEXT NOT NULL,
			target_memory_id  TEXT NOT NULL DEFAULT '',
			candidate_ids_json TEXT NOT NULL DEFAULT '[]',
			before_json       TEXT NOT NULL DEFAULT '',
			after_json        TEXT NOT NULL DEFAULT '',
			reason            TEXT NOT NULL DEFAULT '',
			execution_model   TEXT NOT NULL DEFAULT '',
			idempotency_key   TEXT NOT NULL,
			created_at        INTEGER NOT NULL
		)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS idx_memory_audit_idempotency
			ON memory_audit_events(idempotency_key, operation, target_memory_id)`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}

func addColumnIfMissing(tx *sql.Tx, table, column, definition string) error {
	rows, err := tx.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return err
	}
	found := false
	for rows.Next() {
		var cid int
		var name, columnType string
		var notNull, primaryKey int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			_ = rows.Close()
			return err
		}
		if name == column {
			found = true
		}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if found {
		return nil
	}
	_, err = tx.Exec("ALTER TABLE " + table + " ADD COLUMN " + column + " " + definition)
	return err
}
