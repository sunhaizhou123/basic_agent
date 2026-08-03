package repository

import (
	"basic_agent/internal/memory/domain"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Compile-time interface satisfaction check.
var _ Repository = (*InMemoryRepository)(nil)

// InMemoryRepository implements the full Repository interface using in-memory
// data structures. It has zero external dependencies and is suitable for
// testing, development, and single-process scenarios.
//
// All methods are safe for concurrent use. Owner isolation is enforced by
// checking tenantID + userID on every operation, matching the security
// semantics of SQLiteRepository.
type InMemoryRepository struct {
	mu         sync.RWMutex
	memories   map[string]*domain.Memory // key: memory ID
	candidates map[string]*domain.MemoryCandidate
	settings   map[string]*domain.UserMemorySettings // key: tenantID + "\x00" + userID
	sessions   map[string]*domain.SessionState       // key: tenantID + "\x00" + userID + "\x00" + sessionID
	jobs       map[string]*domain.Job
	auditLog   []auditEntry
}

type auditEntry struct {
	ID             string
	Scope          domain.Scope
	Operation      domain.ConsolidationOperation
	TargetMemoryID string
	CandidateIDs   []string
	Before         string
	After          string
	Reason         string
	Model          string
	IdempotencyKey string
	CreatedAt      time.Time
}

// NewInMemoryRepository creates a new InMemoryRepository.
func NewInMemoryRepository() *InMemoryRepository {
	return &InMemoryRepository{
		memories:   make(map[string]*domain.Memory),
		candidates: make(map[string]*domain.MemoryCandidate),
		settings:   make(map[string]*domain.UserMemorySettings),
		sessions:   make(map[string]*domain.SessionState),
		jobs:       make(map[string]*domain.Job),
	}
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

func (r *InMemoryRepository) applyConsolidationActionLocked(scope domain.Scope, action domain.ConsolidationAction, now time.Time) error {
	switch action.Operation {
	case domain.OperationCreate:
		if action.NewMemory == nil {
			return errors.New("CREATE requires new_memory")
		}
		return r.insertFormalMemoryLocked(scope, action.NewMemory, now)
	case domain.OperationUpdate, domain.OperationMerge:
		if action.TargetMemory == nil || action.NewMemory == nil {
			return fmt.Errorf("%s requires target_memory and new_memory", action.Operation)
		}
		return r.updateFormalMemoryLocked(scope, action.TargetMemory.ID, action.NewMemory, now)
	case domain.OperationSupersede:
		if action.TargetMemory == nil || action.NewMemory == nil {
			return errors.New("SUPERSEDE requires target_memory and new_memory")
		}
		if action.NewMemory.ID == "" {
			action.NewMemory.ID = uuid.NewString()
		}
		target, ok := r.memories[action.TargetMemory.ID]
		if !ok || target.TenantID != scope.TenantID || target.UserID != scope.UserID || target.Status != domain.StatusActive {
			return ErrMemoryNotFound
		}
		target.Status = domain.StatusSuperseded
		supersededBy := action.NewMemory.ID
		target.SupersededBy = &supersededBy
		target.Version++
		target.UpdatedAt = now
		return r.insertFormalMemoryLocked(scope, action.NewMemory, now)
	case domain.OperationExpire:
		if action.TargetMemory == nil {
			return errors.New("EXPIRE requires target_memory")
		}
		target, ok := r.memories[action.TargetMemory.ID]
		if !ok || target.TenantID != scope.TenantID || target.UserID != scope.UserID {
			return ErrMemoryNotFound
		}
		target.Status = domain.StatusExpired
		target.Version++
		target.UpdatedAt = now
		return nil
	case domain.OperationReview:
		if action.NewMemory != nil {
			action.NewMemory.Status = domain.StatusPendingReview
			return r.insertFormalMemoryLocked(scope, action.NewMemory, now)
		}
		return nil
	case domain.OperationIgnore:
		return nil
	default:
		return fmt.Errorf("unsupported consolidation operation %q", action.Operation)
	}
}

func (r *InMemoryRepository) insertFormalMemoryLocked(scope domain.Scope, memory *domain.Memory, now time.Time) error {
	if memory.ID == "" {
		memory.ID = uuid.NewString()
	}
	if memory.Status == "" {
		memory.Status = domain.StatusActive
	}
	if memory.Version <= 0 {
		memory.Version = 1
	}
	if memory.Origin == "" {
		memory.Origin = domain.OriginAutomatic
	}
	memory.CreatedAt = now
	memory.UpdatedAt = now
	memory.TenantID = scope.TenantID
	memory.UserID = scope.UserID
	normalizeMemoryPartition(memory)
	cp := *memory
	r.memories[cp.ID] = &cp
	*memory = cp
	return nil
}

func (r *InMemoryRepository) updateFormalMemoryLocked(scope domain.Scope, id string, memory *domain.Memory, now time.Time) error {
	existing, ok := r.memories[id]
	if !ok || existing.TenantID != scope.TenantID || existing.UserID != scope.UserID || existing.Status != domain.StatusActive {
		return ErrMemoryNotFound
	}
	updated := *existing
	updated.Type = memory.Type
	updated.Key = memory.Key
	updated.Origin = memory.Origin
	updated.Content = memory.Content
	updated.Summary = memory.Summary
	updated.Importance = memory.Importance
	updated.Confidence = memory.Confidence
	updated.SourceSessionID = memory.SourceSessionID
	updated.SourceMessageIDs = memory.SourceMessageIDs
	updated.Evidence = memory.Evidence
	updated.ContentHash = memory.ContentHash
	updated.Version++
	updated.UpdatedAt = now
	updated.ExpiresAt = memory.ExpiresAt
	r.memories[id] = &updated
	*memory = updated
	return nil
}

func (r *InMemoryRepository) appendAudit(scope domain.Scope, action domain.ConsolidationAction, model, idempotencyKey string, now time.Time) {
	var targetID string
	if action.TargetMemory != nil {
		targetID = action.TargetMemory.ID
	} else if action.NewMemory != nil {
		targetID = action.NewMemory.ID
	}
	auditScope := scope
	if action.TargetMemory != nil {
		auditScope = action.TargetMemory.ScopeKey()
	} else if action.NewMemory != nil {
		auditScope = action.NewMemory.ScopeKey()
	}
	r.auditLog = append(r.auditLog, auditEntry{
		ID:             uuid.NewString(),
		Scope:          auditScope,
		Operation:      action.Operation,
		TargetMemoryID: targetID,
		CandidateIDs:   action.CandidateIDs,
		Reason:         action.Reason,
		Model:          model,
		IdempotencyKey: idempotencyKey,
		CreatedAt:      now,
	})
	// 防止审计日志无限增长导致内存泄漏：保留最近 1000 条
	const maxAuditEntries = 1000
	if len(r.auditLog) > maxAuditEntries {
		r.auditLog = r.auditLog[len(r.auditLog)-maxAuditEntries:]
	}
}

func matchMemoryScope(m *domain.Memory, query domain.Scope) bool {
	if m.TenantID != query.TenantID || m.UserID != query.UserID {
		return false
	}
	if query.ProjectID != "" && m.ProjectID != query.ProjectID {
		return false
	}
	if query.AgentID != "" && m.AgentID != query.AgentID {
		return false
	}
	if query.SessionID != "" && m.SessionID != query.SessionID {
		return false
	}
	if query.Scope != "" && m.Scope != query.Scope {
		return false
	}
	return true
}

func matchCandidateScope(c *domain.MemoryCandidate, scope domain.Scope) bool {
	if c.TenantID != scope.TenantID || c.UserID != scope.UserID || c.Scope != scope.Scope {
		return false
	}
	switch scope.Scope {
	case domain.ScopeProject, domain.ScopeUserProject:
		return c.ProjectID == scope.ProjectID
	case domain.ScopeAgent:
		return c.ProjectID == scope.ProjectID && c.AgentID == scope.AgentID
	case domain.ScopeSession:
		return c.SourceSessionID == scope.SessionID
	}
	return true
}

func settingsKey(tenantID, userID string) string {
	return tenantID + "\x00" + userID
}

func sessionKey(tenantID, userID, sessionID string) string {
	return tenantID + "\x00" + userID + "\x00" + sessionID
}
