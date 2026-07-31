package store

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
)

const (
	legacyMigrationOrigin = "legacy_migration"
	legacyMemoryScope     = "user"
	legacyStatusActive    = "active"
	legacyStatusReplaced  = "superseded"
)

type legacyMemoryRow struct {
	userID string
	key    string
	value  string
}

type migratedMemory struct {
	userID     string
	tenantID   string
	key        string
	memoryType string
	content    string
	importance float64
}

func migrateLegacyMemory(tx *sql.Tx) error {
	if err := addColumnIfMissing(
		tx, "long_term_memories", "memory_key", "TEXT NOT NULL DEFAULT ''",
	); err != nil {
		return err
	}
	if err := addColumnIfMissing(
		tx, "long_term_memories", "origin", "TEXT NOT NULL DEFAULT 'automatic'",
	); err != nil {
		return err
	}

	exists, err := tableExists(tx, "memories")
	if err != nil {
		return err
	}
	if exists {
		rows, err := tx.Query(`SELECT user_id, key, value FROM memories ORDER BY user_id, key`)
		if err != nil {
			return fmt.Errorf("read legacy memories: %w", err)
		}
		var legacyRows []legacyMemoryRow
		for rows.Next() {
			var row legacyMemoryRow
			if err := rows.Scan(&row.userID, &row.key, &row.value); err != nil {
				_ = rows.Close()
				return fmt.Errorf("scan legacy memory: %w", err)
			}
			legacyRows = append(legacyRows, row)
		}
		if err := rows.Close(); err != nil {
			return err
		}

		tenantByUser, err := loadUserTenants(tx)
		if err != nil {
			return err
		}
		now := time.Now().UTC()
		for _, row := range legacyRows {
			tenantID := tenantByUser[row.userID]
			if tenantID == "" {
				tenantID = "default"
			}
			for _, item := range expandLegacyMemory(row, tenantID) {
				if err := insertMigratedMemory(tx, item, now); err != nil {
					return err
				}
			}
		}
		if _, err := tx.Exec(`DROP TABLE memories`); err != nil {
			return fmt.Errorf("drop legacy memories table: %w", err)
		}
	}

	if _, err := tx.Exec(`
		CREATE UNIQUE INDEX IF NOT EXISTS idx_ltm_active_explicit_key
		ON long_term_memories(tenant_id, user_id, scope, memory_key)
		WHERE memory_key <> '' AND status = 'active'
	`); err != nil {
		return fmt.Errorf("create explicit memory key index: %w", err)
	}
	return nil
}

func tableExists(tx *sql.Tx, table string) (bool, error) {
	var count int
	if err := tx.QueryRow(
		`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table,
	).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func loadUserTenants(tx *sql.Tx) (map[string]string, error) {
	rows, err := tx.Query(`SELECT id, tenant_id FROM users`)
	if err != nil {
		return nil, fmt.Errorf("load user tenants: %w", err)
	}
	defer rows.Close()
	result := map[string]string{}
	for rows.Next() {
		var userID, tenantID string
		if err := rows.Scan(&userID, &tenantID); err != nil {
			return nil, err
		}
		result[userID] = tenantID
	}
	return result, rows.Err()
}

func expandLegacyMemory(row legacyMemoryRow, tenantID string) []migratedMemory {
	base := migratedMemory{
		userID: row.userID, tenantID: tenantID, content: row.value,
		importance: 0.70,
	}
	if row.key == "preferences" {
		preferences := map[string]string{}
		if err := json.Unmarshal([]byte(row.value), &preferences); err == nil && len(preferences) > 0 {
			keys := make([]string, 0, len(preferences))
			for key := range preferences {
				keys = append(keys, key)
			}
			sort.Strings(keys)
			result := make([]migratedMemory, 0, len(keys))
			for _, key := range keys {
				item := base
				item.key = canonicalLegacyKey("preference", key)
				item.memoryType = "user_preference"
				item.content = preferences[key]
				item.importance = 0.80
				result = append(result, item)
			}
			return result
		}
		base.key = "preference:legacy_preferences"
		base.memoryType = "user_preference"
		base.importance = 0.80
		return []migratedMemory{base}
	}

	category, key := splitLegacyKey(row.key)
	base.key = canonicalLegacyKey(category, key)
	switch category {
	case "preference", "habit":
		base.memoryType = "user_preference"
		base.importance = 0.80
	case "history", "fact":
		base.memoryType = "verified_fact"
	default:
		base.memoryType = "verified_fact"
	}
	return []migratedMemory{base}
}

func splitLegacyKey(key string) (string, string) {
	category, value, found := strings.Cut(strings.TrimSpace(key), ":")
	if !found {
		return "fact", strings.TrimSpace(key)
	}
	switch category {
	case "preference", "fact", "habit", "history":
		return category, strings.TrimSpace(value)
	default:
		return "fact", strings.TrimSpace(key)
	}
}

func canonicalLegacyKey(category, key string) string {
	category = strings.TrimSpace(category)
	key = strings.TrimSpace(key)
	if category == "" {
		category = "fact"
	}
	if key == "" {
		key = "legacy"
	}
	return category + ":" + key
}

func insertMigratedMemory(tx *sql.Tx, item migratedMemory, now time.Time) error {
	var activeID, activeHash string
	err := tx.QueryRow(`
		SELECT id, content_hash
		FROM long_term_memories
		WHERE tenant_id = ? AND user_id = ? AND scope = ? AND memory_key = ? AND status = ?
		ORDER BY updated_at DESC LIMIT 1
	`, item.tenantID, item.userID, legacyMemoryScope, item.key, legacyStatusActive).
		Scan(&activeID, &activeHash)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("find migrated memory target: %w", err)
	}

	contentHash := legacyContentHash(item.content)
	status := legacyStatusActive
	var supersededBy any
	if err == nil {
		if activeHash == contentHash {
			return nil
		}
		status = legacyStatusReplaced
		supersededBy = activeID
	}

	id := legacyMemoryID(item)
	_, err = tx.Exec(`
		INSERT OR IGNORE INTO long_term_memories (
			id, tenant_id, user_id, project_id, agent_id, session_id, scope, type,
			memory_key, origin, content, summary, importance, confidence, status,
			source_session_id, source_message_ids_json, evidence_json, content_hash,
			version, use_count, created_at, updated_at, expires_at, superseded_by
		) VALUES (?, ?, ?, '', '', '', ?, ?, ?, ?, ?, ?, ?, 1.0, ?, '', '[]', '[]', ?,
			1, 0, ?, ?, NULL, ?)
	`, id, item.tenantID, item.userID, legacyMemoryScope, item.memoryType,
		item.key, legacyMigrationOrigin, item.content, item.content, item.importance,
		status, contentHash, now.Unix(), now.Unix(), supersededBy,
	)
	if err != nil {
		return fmt.Errorf("insert migrated memory %s: %w", item.key, err)
	}
	return nil
}

func legacyMemoryID(item migratedMemory) string {
	sum := sha256.Sum256([]byte(strings.Join([]string{
		"legacy-memory", item.tenantID, item.userID, item.key, item.content,
	}, "\x1f")))
	return "legacy-" + hex.EncodeToString(sum[:16])
}

var legacyWhitespacePattern = regexp.MustCompile(`\s+`)

func legacyContentHash(content string) string {
	var builder strings.Builder
	lastSpace := false
	for _, character := range strings.ToLower(strings.TrimSpace(content)) {
		if unicode.IsLetter(character) || unicode.IsDigit(character) {
			builder.WriteRune(character)
			lastSpace = false
			continue
		}
		if !lastSpace {
			builder.WriteByte(' ')
			lastSpace = true
		}
	}
	normalized := legacyWhitespacePattern.ReplaceAllString(strings.TrimSpace(builder.String()), " ")
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}
