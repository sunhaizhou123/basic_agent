package memory

import (
	"context"
	"fmt"
	"sync"
	"time"

	"basic_agent/internal/logger"

	"github.com/google/uuid"
)

type MemoryScheduler struct {
	config     Config
	repository Repository
	service    *Service
	workerID   string
	cancel     context.CancelFunc
	wait       sync.WaitGroup
}

func NewMemoryScheduler(config Config, repository Repository, service *Service) (*MemoryScheduler, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if repository == nil || service == nil {
		return nil, fmt.Errorf("memory scheduler repository and service are required")
	}
	return &MemoryScheduler{
		config: config, repository: repository, service: service,
		workerID: "memory-worker-" + uuid.NewString(),
	}, nil
}

func (s *MemoryScheduler) Start(parent context.Context) {
	if !s.config.Enabled || s.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(parent)
	s.cancel = cancel
	s.wait.Add(2)
	go s.scheduleLoop(ctx)
	go s.workerLoop(ctx)
}

func (s *MemoryScheduler) Stop() {
	if s.cancel == nil {
		return
	}
	s.cancel()
	s.wait.Wait()
	s.cancel = nil
}

func (s *MemoryScheduler) scheduleLoop(ctx context.Context) {
	defer s.wait.Done()
	scanInterval := maxDuration(time.Minute, s.config.Extraction.IdleTimeout/4)
	idleTicker := time.NewTicker(scanInterval)
	consolidationTicker := time.NewTicker(s.config.Consolidation.Interval)
	cleanupTicker := time.NewTicker(s.config.CleanupInterval)
	defer idleTicker.Stop()
	defer consolidationTicker.Stop()
	defer cleanupTicker.Stop()

	s.scanIdleSessions(ctx)
	s.scanCandidateThresholds(ctx, s.config.Consolidation.CandidateThreshold)
	for {
		select {
		case <-ctx.Done():
			return
		case <-idleTicker.C:
			s.scanIdleSessions(ctx)
			s.scanCandidateThresholds(ctx, s.config.Consolidation.CandidateThreshold)
		case <-consolidationTicker.C:
			s.scanCandidateThresholds(ctx, 1)
		case <-cleanupTicker.C:
			if _, err := s.service.EnqueueCleanup(ctx); err != nil {
				logger.Warnf("memory cleanup enqueue failed")
			}
		}
	}
}

func (s *MemoryScheduler) workerLoop(ctx context.Context) {
	defer s.wait.Done()
	ticker := time.NewTicker(s.config.WorkerPollInterval)
	defer ticker.Stop()
	s.processAvailableJobs(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.processAvailableJobs(ctx)
		}
	}
}

func (s *MemoryScheduler) processAvailableJobs(ctx context.Context) {
	jobs, err := s.repository.LeaseJobs(
		ctx, s.workerID, time.Now().UTC(), s.config.JobLease, 4,
	)
	if err != nil {
		logger.Warnf("memory job lease failed")
		return
	}
	for _, job := range jobs {
		started := time.Now()
		timeout := s.config.Extraction.Timeout
		jobContext, cancel := context.WithTimeout(ctx, timeout)
		err := s.service.ProcessJob(jobContext, job)
		cancel()
		s.service.metrics.observeDuration(time.Since(started))
		if err == nil {
			if completeErr := s.repository.CompleteJob(
				ctx, s.workerID, job.ID, time.Now().UTC(),
			); completeErr != nil {
				logger.Warnf("memory job completion lease lost job=%s type=%s", job.ID, job.Type)
			}
			continue
		}
		s.service.metrics.backgroundTaskFailureTotal.Add(1)
		retryDelay := time.Duration(1<<min(job.Attempts, 6)) * time.Second
		if failErr := s.repository.FailJob(
			ctx, s.workerID, job.ID, "memory_job_failed",
			"memory background task failed", time.Now().UTC().Add(retryDelay),
		); failErr != nil {
			logger.Warnf("memory job failure state update lost job=%s type=%s", job.ID, job.Type)
		}
		logger.Warnf("memory background task failed job=%s type=%s", job.ID, job.Type)
	}
}

func (s *MemoryScheduler) scanIdleSessions(ctx context.Context) {
	now := time.Now().UTC()
	states, err := s.repository.ListIdleSessions(
		ctx,
		now.Add(-s.config.Extraction.IdleTimeout),
		now.Add(-s.config.Extraction.MaxSessionAge),
		s.config.Extraction.MaxSessionsPerScan,
	)
	if err != nil {
		logger.Warnf("memory idle session scan failed")
		return
	}
	for _, state := range states {
		if !s.sessionCanAutoExtract(state) {
			continue
		}
		scope := Scope{
			TenantID: state.TenantID, UserID: state.UserID, ProjectID: state.ProjectID,
			AgentID: state.AgentID, SessionID: state.SessionID, Scope: ScopeSession,
		}
		if _, err := s.service.EnqueueExtraction(
			ctx, scope, false, false, "idle_timeout",
		); err != nil {
			logger.Warnf("memory idle extraction enqueue failed session=%s", state.SessionID)
		}
	}
}

func (s *MemoryScheduler) sessionCanAutoExtract(state SessionState) bool {
	if !state.GenerateMemories || state.Anonymous || state.Test || state.HealthCheck {
		return false
	}
	if s.config.Extraction.ExcludeActiveSessions && state.Active {
		return false
	}
	if s.config.Extraction.ExcludeSubagentSessions && state.Subagent {
		return false
	}
	if s.config.Extraction.ExcludeEphemeral && state.Ephemeral {
		return false
	}
	return !(s.config.DisableGenerationOnExternalContext && state.ExternalContext)
}

func (s *MemoryScheduler) scanCandidateThresholds(ctx context.Context, threshold int) {
	scopes, err := s.repository.PendingCandidateScopes(ctx, threshold, 100)
	if err != nil {
		logger.Warnf("memory candidate scope scan failed")
		return
	}
	for _, scope := range scopes {
		if _, err := s.service.EnqueueConsolidation(ctx, scope, "scheduled"); err != nil {
			logger.Warnf(
				"memory consolidation enqueue failed tenant=%s user=%s scope=%s",
				scope.TenantID, scope.UserID, scope.Scope,
			)
		}
	}
}

func minDuration(left, right time.Duration) time.Duration {
	if left < right {
		return left
	}
	return right
}

func maxDuration(left, right time.Duration) time.Duration {
	if left > right {
		return left
	}
	return right
}
