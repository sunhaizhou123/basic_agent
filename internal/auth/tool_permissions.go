package auth

import (
	"context"
	"database/sql"
	"fmt"
	"sync"
	"time"
)

// ToolPermissionOverride is an admin-configured permission decision for a
// (tool, role) pair. When present, it takes precedence over the meta-driven
// ACL and the static role permission maps.
type ToolPermissionOverride struct {
	ToolName  string `json:"tool_name"`
	Role      string `json:"role"`
	Allowed   bool   `json:"allowed"`
	UpdatedAt int64  `json:"updated_at"`
}

// ToolPermissionStore persists admin-configured tool permission overrides.
// Overrides are optional; absence falls back to the default ACL logic.
type ToolPermissionStore interface {
	// GetOverride returns the override for (toolName, role). The second return
	// is false when no override is set, meaning the default ACL applies.
	GetOverride(ctx context.Context, toolName, role string) (ToolPermissionOverride, bool)
	// ListOverrides returns all configured overrides.
	ListOverrides(ctx context.Context) []ToolPermissionOverride
	// SetOverride creates or updates an override.
	SetOverride(ctx context.Context, toolName, role string, allowed bool) error
	// DeleteOverride removes an override, reverting to the default ACL.
	DeleteOverride(ctx context.Context, toolName, role string) error
}

// EffectivePermission computes whether role may use toolName. Precedence:
//  1. An explicit override (if the store has one) — admin-configured decisions
//     take precedence over all default logic, including the deny list.
//  2. The static deny list (roleDeniedPermissions) — a hard security boundary
//     that applies when no override is set.
//  3. ToolMeta-driven derivation (when a provider supplies meta).
//  4. The static allow map (rolePermissions).
func EffectivePermission(ctx context.Context, role, toolName string, metaProvider ToolMetaProvider, overrides ToolPermissionStore) bool {
	if overrides != nil {
		if override, ok := overrides.GetOverride(ctx, toolName, role); ok {
			return override.Allowed
		}
	}
	if IsExplicitlyDenied(role, toolName) {
		return false
	}
	if metaProvider != nil {
		if meta, ok := metaProvider.GetToolMetaBrief(toolName); ok {
			return HasPermissionForMeta(role, meta)
		}
	}
	return HasPermission(role, toolName)
}

// DefaultPermission computes the default (non-overridden) permission for role
// on toolName. It applies the deny list, ToolMeta derivation, and the static
// allow map — the same logic EffectivePermission uses when no override exists.
// The UI uses this to detect when a toggle has been returned to its default
// state so the redundant override can be deleted.
func DefaultPermission(role, toolName string, metaProvider ToolMetaProvider) bool {
	if IsExplicitlyDenied(role, toolName) {
		return false
	}
	if metaProvider != nil {
		if meta, ok := metaProvider.GetToolMetaBrief(toolName); ok {
			return HasPermissionForMeta(role, meta)
		}
	}
	return HasPermission(role, toolName)
}

// InMemoryToolPermissionStore is a non-persistent override store used as a
// default and in tests. All access is guarded by a mutex; GetOverride returns
// a copy so callers cannot mutate stored state.
type InMemoryToolPermissionStore struct {
	mu        sync.Mutex
	overrides map[string]ToolPermissionOverride
}

// NewInMemoryToolPermissionStore creates an empty in-memory override store.
func NewInMemoryToolPermissionStore() *InMemoryToolPermissionStore {
	return &InMemoryToolPermissionStore{overrides: make(map[string]ToolPermissionOverride)}
}

func overrideKey(toolName, role string) string {
	return toolName + "\x00" + role
}

func (s *InMemoryToolPermissionStore) GetOverride(_ context.Context, toolName, role string) (ToolPermissionOverride, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	override, ok := s.overrides[overrideKey(toolName, role)]
	return override, ok
}

func (s *InMemoryToolPermissionStore) ListOverrides(_ context.Context) []ToolPermissionOverride {
	s.mu.Lock()
	defer s.mu.Unlock()
	result := make([]ToolPermissionOverride, 0, len(s.overrides))
	for _, override := range s.overrides {
		result = append(result, override)
	}
	return result
}

func (s *InMemoryToolPermissionStore) SetOverride(_ context.Context, toolName, role string, allowed bool) error {
	if err := validateRole(role); err != nil {
		return err
	}
	if toolName == "" {
		return &AuthError{Message: "tool name is required"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.overrides[overrideKey(toolName, role)] = ToolPermissionOverride{
		ToolName: toolName, Role: role, Allowed: allowed, UpdatedAt: time.Now().Unix(),
	}
	return nil
}

func (s *InMemoryToolPermissionStore) DeleteOverride(_ context.Context, toolName, role string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.overrides, overrideKey(toolName, role))
	return nil
}

// SQLiteToolPermissionStore persists tool permission overrides in SQLite.
type SQLiteToolPermissionStore struct {
	db *sql.DB
}

// NewSQLiteToolPermissionStore creates a SQLite-backed override store. The
// tool_permission_overrides table must already exist (created by store.InitDB).
func NewSQLiteToolPermissionStore(db *sql.DB) *SQLiteToolPermissionStore {
	return &SQLiteToolPermissionStore{db: db}
}

// EnsureTable creates the tool_permission_overrides table if it does not exist.
// Called during startup so the store is self-contained.
func (s *SQLiteToolPermissionStore) EnsureTable() error {
	const ddl = `CREATE TABLE IF NOT EXISTS tool_permission_overrides (
		tool_name  TEXT NOT NULL,
		role       TEXT NOT NULL,
		allowed    INTEGER NOT NULL DEFAULT 1,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (tool_name, role)
	)`
	_, err := s.db.Exec(ddl)
	return err
}

func (s *SQLiteToolPermissionStore) GetOverride(ctx context.Context, toolName, role string) (ToolPermissionOverride, bool) {
	var allowed int
	var updatedAt int64
	err := s.db.QueryRowContext(ctx,
		"SELECT allowed, updated_at FROM tool_permission_overrides WHERE tool_name = ? AND role = ?",
		toolName, role,
	).Scan(&allowed, &updatedAt)
	if err != nil {
		return ToolPermissionOverride{}, false
	}
	return ToolPermissionOverride{
		ToolName: toolName, Role: role, Allowed: allowed != 0, UpdatedAt: updatedAt,
	}, true
}

func (s *SQLiteToolPermissionStore) ListOverrides(ctx context.Context) []ToolPermissionOverride {
	rows, err := s.db.QueryContext(ctx,
		"SELECT tool_name, role, allowed, updated_at FROM tool_permission_overrides ORDER BY tool_name, role",
	)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var result []ToolPermissionOverride
	for rows.Next() {
		var override ToolPermissionOverride
		var allowed int
		if err := rows.Scan(&override.ToolName, &override.Role, &allowed, &override.UpdatedAt); err == nil {
			override.Allowed = allowed != 0
			result = append(result, override)
		}
	}
	return result
}

func (s *SQLiteToolPermissionStore) SetOverride(ctx context.Context, toolName, role string, allowed bool) error {
	if err := validateRole(role); err != nil {
		return err
	}
	if toolName == "" {
		return &AuthError{Message: "tool name is required"}
	}
	allowedInt := 0
	if allowed {
		allowedInt = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO tool_permission_overrides (tool_name, role, allowed, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(tool_name, role) DO UPDATE SET allowed = excluded.allowed, updated_at = excluded.updated_at`,
		toolName, role, allowedInt, time.Now().Unix(),
	)
	if err != nil {
		return fmt.Errorf("set tool permission override: %w", err)
	}
	return nil
}

func (s *SQLiteToolPermissionStore) DeleteOverride(ctx context.Context, toolName, role string) error {
	_, err := s.db.ExecContext(ctx,
		"DELETE FROM tool_permission_overrides WHERE tool_name = ? AND role = ?",
		toolName, role,
	)
	if err != nil {
		return fmt.Errorf("delete tool permission override: %w", err)
	}
	return nil
}
