package repository

import (
	"basic_agent/internal/memory/domain"
	"context"
	"time"
)

type MemoryRepository interface {
	ListMemories(ctx context.Context, query domain.MemoryListQuery) ([]domain.Memory, error)
	GetMemory(ctx context.Context, scope domain.Scope, id string) (*domain.Memory, error)
	UpsertExplicitMemory(ctx context.Context, scope domain.Scope, item domain.Memory) (*domain.Memory, error)
	UpdateMemory(ctx context.Context, scope domain.Scope, id string, update domain.MemoryUpdate) (*domain.Memory, error)
	DeleteMemory(ctx context.Context, scope domain.Scope, id string) error
	ListRetrievalPool(ctx context.Context, scope domain.Scope, now time.Time, limit int) ([]domain.Memory, error)
	ApplyConsolidation(ctx context.Context, scope domain.Scope, actions []domain.ConsolidationAction, model, idempotencyKey string) error
	TouchUsage(ctx context.Context, scope domain.Scope, ids []string, usedAt time.Time) error
	Cleanup(ctx context.Context, now time.Time, lowValueBefore time.Time) (int64, error)
}

type MemoryCandidateRepository interface {
	CreateCandidates(ctx context.Context, candidates []domain.MemoryCandidate) error
	ListPendingCandidates(ctx context.Context, scope domain.Scope, limit int) ([]domain.MemoryCandidate, error)
	PendingCandidateScopes(ctx context.Context, threshold, limit int) ([]domain.Scope, error)
}

type MemorySettingsRepository interface {
	GetUserSettings(ctx context.Context, tenantID, userID string, defaults domain.UserMemorySettings) (domain.UserMemorySettings, error)
	UpdateUserSettings(ctx context.Context, settings domain.UserMemorySettings) error
	GetSessionState(ctx context.Context, scope domain.Scope, defaults domain.SessionMemoryPolicy) (domain.SessionState, error)
	UpsertSessionState(ctx context.Context, state domain.SessionState) error
	ListIdleSessions(ctx context.Context, before, after time.Time, limit int) ([]domain.SessionState, error)
	LoadExtractionSession(ctx context.Context, scope domain.Scope) (*domain.ExtractionSession, error)
	MarkSessionExtracted(ctx context.Context, scope domain.Scope, extractedAt time.Time) error
}

type MemoryJobRepository interface {
	EnqueueJob(ctx context.Context, job domain.Job) (bool, error)
	LeaseJobs(ctx context.Context, workerID string, now time.Time, lease time.Duration, limit int) ([]domain.Job, error)
	CompleteJob(ctx context.Context, workerID, jobID string, completedAt time.Time) error
	FailJob(ctx context.Context, workerID, jobID, errorCode, safeMessage string, retryAt time.Time) error
}

type Repository interface {
	MemoryRepository
	MemoryCandidateRepository
	MemorySettingsRepository
	MemoryJobRepository
}
