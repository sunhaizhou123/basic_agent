package repository

import (
	"basic_agent/internal/memory/domain"
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
)

func (r *InMemoryRepository) EnqueueJob(ctx context.Context, job domain.Job) (bool, error) {
	if err := job.Scope.Validate(); err != nil {
		return false, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if job.ID == "" {
		job.ID = uuid.NewString()
	}
	if job.Status == "" {
		job.Status = domain.JobPending
	}
	if job.MaxAttempts <= 0 {
		job.MaxAttempts = 3
	}
	now := time.Now().UTC()
	if job.RunAfter.IsZero() {
		job.RunAfter = now
	}
	job.CreatedAt = now
	job.UpdatedAt = now

	// Idempotency check: if a job with the same idempotency key exists for
	// the same scope and type, skip (INSERT OR IGNORE semantics).
	if job.IdempotencyKey != "" {
		for _, existing := range r.jobs {
			if existing.Type == job.Type && existing.IdempotencyKey == job.IdempotencyKey &&
				existing.Scope.TenantID == job.Scope.TenantID && existing.Scope.UserID == job.Scope.UserID &&
				existing.Scope.ProjectID == job.Scope.ProjectID && existing.Scope.AgentID == job.Scope.AgentID &&
				existing.Scope.SessionID == job.Scope.SessionID {
				return false, nil
			}
		}
	}

	if _, exists := r.jobs[job.ID]; exists {
		return false, nil
	}
	cp := job
	r.jobs[cp.ID] = &cp
	return true, nil
}

func (r *InMemoryRepository) LeaseJobs(
	ctx context.Context,
	workerID string,
	now time.Time,
	lease time.Duration,
	limit int,
) ([]domain.Job, error) {
	if strings.TrimSpace(workerID) == "" {
		return nil, errors.New("worker_id is required")
	}
	if limit <= 0 {
		limit = 4
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	// Find eligible jobs: pending/failed or expired running, not exceeded max attempts
	var eligible []string
	for _, job := range r.jobs {
		if job.RunAfter.After(now) {
			continue
		}
		if job.Attempts >= job.MaxAttempts {
			continue
		}
		if job.LockedUntil != nil && job.LockedUntil.After(now) {
			continue
		}
		switch job.Status {
		case domain.JobPending, domain.JobFailed:
			eligible = append(eligible, job.ID)
		case domain.JobRunning:
			if job.LockedUntil != nil && !job.LockedUntil.After(now) {
				eligible = append(eligible, job.ID)
			}
		}
	}
	sort.Slice(eligible, func(i, j int) bool {
		return r.jobs[eligible[i]].CreatedAt.Before(r.jobs[eligible[j]].CreatedAt)
	})
	if len(eligible) > limit {
		eligible = eligible[:limit]
	}

	lockedUntil := now.Add(lease)
	var leased []domain.Job
	for _, id := range eligible {
		job := r.jobs[id]

		// Check for active jobs of the same type and scope (no concurrent runs)
		hasActive := false
		for _, other := range r.jobs {
			if other.ID == job.ID {
				continue
			}
			if other.Status != domain.JobRunning || other.LockedUntil == nil || !other.LockedUntil.After(now) {
				continue
			}
			if other.Type != job.Type || other.Scope.TenantID != job.Scope.TenantID || other.Scope.UserID != job.Scope.UserID {
				continue
			}
			switch job.Type {
			case domain.JobExtract:
				if other.Scope.SessionID == job.Scope.SessionID {
					hasActive = true
				}
			case domain.JobConsolidate:
				if other.Scope.ProjectID == job.Scope.ProjectID && other.Scope.AgentID == job.Scope.AgentID &&
					other.Scope.SessionID == job.Scope.SessionID && other.Scope.Scope == job.Scope.Scope {
					hasActive = true
				}
			case domain.JobCleanup:
				hasActive = true
			}
			if hasActive {
				break
			}
		}
		if hasActive {
			continue
		}

		job.Status = domain.JobRunning
		job.LockedBy = workerID
		job.LockedUntil = &lockedUntil
		job.Attempts++
		job.UpdatedAt = now
		cp := *job
		leased = append(leased, cp)
	}
	return leased, nil
}

func (r *InMemoryRepository) CompleteJob(
	ctx context.Context,
	workerID, jobID string,
	completedAt time.Time,
) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	job, ok := r.jobs[jobID]
	if !ok || job.Status != domain.JobRunning || job.LockedBy != workerID {
		return errors.New("memory job lease lost")
	}
	job.Status = domain.JobCompleted
	job.LockedBy = ""
	job.LockedUntil = nil
	job.UpdatedAt = completedAt
	return nil
}

func (r *InMemoryRepository) FailJob(
	ctx context.Context,
	workerID, jobID, errorCode, safeMessage string,
	retryAt time.Time,
) error {
	if len(safeMessage) > 256 {
		safeMessage = safeMessage[:256]
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	job, ok := r.jobs[jobID]
	if !ok || job.Status != domain.JobRunning || job.LockedBy != workerID {
		return errors.New("memory job lease lost")
	}
	job.Status = domain.JobFailed
	job.LockedBy = ""
	job.LockedUntil = nil
	job.RunAfter = retryAt
	job.UpdatedAt = time.Now().UTC()
	return nil
}
