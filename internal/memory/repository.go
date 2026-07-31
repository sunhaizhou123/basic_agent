package memory

import (
	"context"
	"time"
)

type MemoryRepository interface {
	ListMemories(ctx context.Context, query MemoryListQuery) ([]Memory, error)
	GetMemory(ctx context.Context, scope Scope, id string) (*Memory, error)
	UpsertExplicitMemory(ctx context.Context, scope Scope, item Memory) (*Memory, error)
	UpdateMemory(ctx context.Context, scope Scope, id string, update MemoryUpdate) (*Memory, error)
	DeleteMemory(ctx context.Context, scope Scope, id string) error
	ListRetrievalPool(ctx context.Context, scope Scope, now time.Time, limit int) ([]Memory, error)
	ApplyConsolidation(ctx context.Context, scope Scope, actions []ConsolidationAction, model, idempotencyKey string) error
	TouchUsage(ctx context.Context, scope Scope, ids []string, usedAt time.Time) error
	Cleanup(ctx context.Context, now time.Time, lowValueBefore time.Time) (int64, error)
}

type MemoryCandidateRepository interface {
	CreateCandidates(ctx context.Context, candidates []MemoryCandidate) error
	ListPendingCandidates(ctx context.Context, scope Scope, limit int) ([]MemoryCandidate, error)
	PendingCandidateScopes(ctx context.Context, threshold, limit int) ([]Scope, error)
}

type MemorySettingsRepository interface {
	GetUserSettings(ctx context.Context, tenantID, userID string, defaults UserMemorySettings) (UserMemorySettings, error)
	UpdateUserSettings(ctx context.Context, settings UserMemorySettings) error
	GetSessionState(ctx context.Context, scope Scope, defaults SessionMemoryPolicy) (SessionState, error)
	UpsertSessionState(ctx context.Context, state SessionState) error
	ListIdleSessions(ctx context.Context, before, after time.Time, limit int) ([]SessionState, error)
	LoadExtractionSession(ctx context.Context, scope Scope) (*ExtractionSession, error)
	MarkSessionExtracted(ctx context.Context, scope Scope, extractedAt time.Time) error
}

type MemoryJobRepository interface {
	EnqueueJob(ctx context.Context, job Job) (bool, error)
	LeaseJobs(ctx context.Context, workerID string, now time.Time, lease time.Duration, limit int) ([]Job, error)
	CompleteJob(ctx context.Context, workerID, jobID string, completedAt time.Time) error
	FailJob(ctx context.Context, workerID, jobID, errorCode, safeMessage string, retryAt time.Time) error
}

type Repository interface {
	MemoryRepository
	MemoryCandidateRepository
	MemorySettingsRepository
	MemoryJobRepository
}
