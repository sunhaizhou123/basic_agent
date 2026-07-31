package memory

import (
	"errors"
	"strings"
	"time"
)

type MemoryScope string

const (
	ScopeUser        MemoryScope = "user"
	ScopeProject     MemoryScope = "project"
	ScopeAgent       MemoryScope = "agent"
	ScopeUserProject MemoryScope = "user_project"
	ScopeSession     MemoryScope = "session"
)

type MemoryType string

const (
	TypeUserPreference MemoryType = "user_preference"
	TypeVerifiedFact   MemoryType = "verified_fact"
)

type MemoryOrigin string

const (
	OriginAutomatic       MemoryOrigin = "automatic"
	OriginExplicit        MemoryOrigin = "explicit"
	OriginLegacyMigration MemoryOrigin = "legacy_migration"
)

type MemoryStatus string

const (
	StatusActive        MemoryStatus = "active"
	StatusExpired       MemoryStatus = "expired"
	StatusSuperseded    MemoryStatus = "superseded"
	StatusDeleted       MemoryStatus = "deleted"
	StatusPendingReview MemoryStatus = "pending_review"
)

type CandidateDecision string

const (
	CandidatePending    CandidateDecision = "pending"
	CandidateAccepted   CandidateDecision = "accepted"
	CandidateRejected   CandidateDecision = "rejected"
	CandidateIgnored    CandidateDecision = "ignored"
	CandidateReview     CandidateDecision = "pending_review"
	CandidateSuperseded CandidateDecision = "superseded"
)

type ConsolidationOperation string

const (
	OperationCreate    ConsolidationOperation = "CREATE"
	OperationUpdate    ConsolidationOperation = "UPDATE"
	OperationMerge     ConsolidationOperation = "MERGE"
	OperationSupersede ConsolidationOperation = "SUPERSEDE"
	OperationExpire    ConsolidationOperation = "EXPIRE"
	OperationIgnore    ConsolidationOperation = "IGNORE"
	OperationReview    ConsolidationOperation = "REVIEW"
)

type MemoryEvidence struct {
	MessageID string `json:"message_id"`
	Role      string `json:"role,omitempty"`
}

type Scope struct {
	TenantID  string      `json:"tenant_id"`
	UserID    string      `json:"user_id"`
	ProjectID string      `json:"project_id,omitempty"`
	AgentID   string      `json:"agent_id,omitempty"`
	SessionID string      `json:"session_id,omitempty"`
	Scope     MemoryScope `json:"scope,omitempty"`
}

func (s Scope) Validate() error {
	if strings.TrimSpace(s.TenantID) == "" || strings.TrimSpace(s.UserID) == "" {
		return errors.New("memory tenant and user scope are required")
	}
	switch s.Scope {
	case "", ScopeUser:
	case ScopeProject, ScopeUserProject:
		if strings.TrimSpace(s.ProjectID) == "" {
			return errors.New("project memory scope requires project_id")
		}
	case ScopeAgent:
		if strings.TrimSpace(s.AgentID) == "" {
			return errors.New("agent memory scope requires agent_id")
		}
	case ScopeSession:
		if strings.TrimSpace(s.SessionID) == "" {
			return errors.New("session memory scope requires session_id")
		}
	default:
		return errors.New("unsupported memory scope")
	}
	return nil
}

type Memory struct {
	ID               string           `json:"id"`
	TenantID         string           `json:"tenant_id"`
	UserID           string           `json:"user_id"`
	ProjectID        string           `json:"project_id,omitempty"`
	AgentID          string           `json:"agent_id,omitempty"`
	SessionID        string           `json:"session_id,omitempty"`
	Scope            MemoryScope      `json:"scope"`
	Type             MemoryType       `json:"type"`
	Key              string           `json:"key,omitempty"`
	Origin           MemoryOrigin     `json:"origin"`
	Content          string           `json:"content"`
	Summary          string           `json:"summary"`
	Importance       float64          `json:"importance"`
	Confidence       float64          `json:"confidence"`
	Status           MemoryStatus     `json:"status"`
	SourceSessionID  string           `json:"source_session_id"`
	SourceMessageIDs []string         `json:"source_message_ids"`
	Evidence         []MemoryEvidence `json:"evidence"`
	ContentHash      string           `json:"content_hash"`
	Version          int              `json:"version"`
	UseCount         int64            `json:"use_count"`
	LastUsedAt       *time.Time       `json:"last_used_at,omitempty"`
	CreatedAt        time.Time        `json:"created_at"`
	UpdatedAt        time.Time        `json:"updated_at"`
	ExpiresAt        *time.Time       `json:"expires_at,omitempty"`
	SupersededBy     *string          `json:"superseded_by,omitempty"`
}

func (m Memory) ScopeKey() Scope {
	scope := Scope{
		TenantID:  m.TenantID,
		UserID:    m.UserID,
		ProjectID: m.ProjectID,
		AgentID:   m.AgentID,
		SessionID: m.SessionID,
		Scope:     m.Scope,
	}
	normalizeScopePartition(&scope)
	return scope
}

type MemoryCandidate struct {
	ID              string            `json:"id"`
	TenantID        string            `json:"tenant_id"`
	UserID          string            `json:"user_id"`
	ProjectID       string            `json:"project_id,omitempty"`
	AgentID         string            `json:"agent_id,omitempty"`
	SourceSessionID string            `json:"source_session_id"`
	Content         string            `json:"content"`
	Type            MemoryType        `json:"type"`
	Scope           MemoryScope       `json:"scope"`
	Importance      float64           `json:"importance"`
	Confidence      float64           `json:"confidence"`
	Evidence        []MemoryEvidence  `json:"evidence"`
	Decision        CandidateDecision `json:"decision"`
	Reason          string            `json:"reason"`
	ContentHash     string            `json:"content_hash"`
	Explicit        bool              `json:"explicit"`
	IdempotencyKey  string            `json:"idempotency_key"`
	CreatedAt       time.Time         `json:"created_at"`
	ProcessedAt     *time.Time        `json:"processed_at,omitempty"`
}

func (c MemoryCandidate) ScopeKey() Scope {
	scope := Scope{
		TenantID:  c.TenantID,
		UserID:    c.UserID,
		ProjectID: c.ProjectID,
		AgentID:   c.AgentID,
		SessionID: c.SourceSessionID,
		Scope:     c.Scope,
	}
	normalizeScopePartition(&scope)
	return scope
}

func normalizeScopePartition(scope *Scope) {
	if scope == nil {
		return
	}
	switch scope.Scope {
	case ScopeUser:
		scope.ProjectID = ""
		scope.AgentID = ""
		scope.SessionID = ""
	case ScopeProject, ScopeUserProject:
		scope.AgentID = ""
		scope.SessionID = ""
	case ScopeAgent:
		scope.SessionID = ""
	case ScopeSession:
		// Session memories retain every parent partition.
	}
}

type SessionMemoryPolicy struct {
	UseMemories      bool `json:"use_memories"`
	GenerateMemories bool `json:"generate_memories"`
}

type UserMemorySettings struct {
	TenantID         string    `json:"tenant_id"`
	UserID           string    `json:"user_id"`
	Enabled          bool      `json:"enabled"`
	UseMemories      bool      `json:"use_memories"`
	GenerateMemories bool      `json:"generate_memories"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type SessionState struct {
	TenantID         string
	UserID           string
	ProjectID        string
	AgentID          string
	SessionID        string
	UseMemories      bool
	GenerateMemories bool
	ExternalContext  bool
	Active           bool
	Subagent         bool
	Ephemeral        bool
	Test             bool
	HealthCheck      bool
	Anonymous        bool
	Archived         bool
	CreatedAt        time.Time
	LastActivityAt   time.Time
	LastExtractedAt  *time.Time
}

type SessionMessage struct {
	ID      string
	Role    string
	Content string
}

type ExtractionSession struct {
	State    SessionState
	Messages []SessionMessage
}

type ConsolidationAction struct {
	Operation    ConsolidationOperation `json:"operation"`
	TargetMemory *Memory                `json:"target_memory,omitempty"`
	NewMemory    *Memory                `json:"new_memory,omitempty"`
	CandidateIDs []string               `json:"candidate_ids"`
	Reason       string                 `json:"reason"`
}

type JobType string

const (
	JobExtract     JobType = "extract"
	JobConsolidate JobType = "consolidate"
	JobCleanup     JobType = "cleanup"
)

type JobStatus string

const (
	JobPending   JobStatus = "pending"
	JobRunning   JobStatus = "running"
	JobCompleted JobStatus = "completed"
	JobFailed    JobStatus = "failed"
)

type Job struct {
	ID             string
	Type           JobType
	Scope          Scope
	Status         JobStatus
	PayloadJSON    string
	IdempotencyKey string
	Attempts       int
	MaxAttempts    int
	RunAfter       time.Time
	LockedBy       string
	LockedUntil    *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type MemoryListQuery struct {
	Scope  Scope
	Status MemoryStatus
	Type   MemoryType
	Limit  int
}

type MemoryUpdate struct {
	Content    *string       `json:"content,omitempty"`
	Summary    *string       `json:"summary,omitempty"`
	Importance *float64      `json:"importance,omitempty"`
	Confidence *float64      `json:"confidence,omitempty"`
	Status     *MemoryStatus `json:"status,omitempty"`
	ExpiresAt  **time.Time   `json:"expires_at,omitempty"`
}

func IsValidMemoryType(value MemoryType) bool {
	switch value {
	case TypeUserPreference, TypeVerifiedFact:
		return true
	default:
		return false
	}
}

func IsValidMemoryScope(value MemoryScope) bool {
	switch value {
	case ScopeUser, ScopeProject, ScopeAgent, ScopeUserProject, ScopeSession:
		return true
	default:
		return false
	}
}

func IsValidMemoryStatus(value MemoryStatus) bool {
	switch value {
	case StatusActive, StatusExpired, StatusSuperseded, StatusDeleted, StatusPendingReview:
		return true
	default:
		return false
	}
}
