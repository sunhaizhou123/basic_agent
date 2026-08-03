// Package tools provides built-in tool implementations for the Agent framework.
//
// Tools that require external dependencies (database, stores, services) receive
// them via the ToolDeps struct and are implemented as methods on *ToolDeps.
// Pure tools that need no external state remain as package-level functions.
package tools

import (
	"database/sql"

	"basic_agent/internal/auth"
	"basic_agent/internal/background"
	"basic_agent/internal/cron"
	checkpoint "basic_agent/internal/memory/checkpoint"
	memservice "basic_agent/internal/memory/service"
)

// ToolDeps holds all injectable dependencies for tool functions.
// Nil fields are valid for subsets of tools; each tool method checks only
// the deps it needs and returns a clear error when a required dep is missing.
type ToolDeps struct {
	DB              *sql.DB
	CronScheduler   cron.Scheduler
	SessionStore    auth.SessionStore
	UserStore       auth.UserStore
	CheckpointStore checkpoint.CheckpointStore
	MemoryService   *memservice.Service
	BackgroundMgr   *background.Manager
}
