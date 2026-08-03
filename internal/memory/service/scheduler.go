package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"basic_agent/internal/logger"
	"basic_agent/internal/memory/config"
	"basic_agent/internal/memory/domain"
	"basic_agent/internal/memory/repository"

	"github.com/google/uuid"
)

type MemoryScheduler struct {
	cfg      config.Config
	repo     repository.Repository
	service  *Service
	workerID string
	cancel   context.CancelFunc
	wait     sync.WaitGroup
}

func NewMemoryScheduler(cfg config.Config, repo repository.Repository, service *Service) (*MemoryScheduler, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if repo == nil || service == nil {
		return nil, fmt.Errorf("memory scheduler repository and service are required")
	}
	return &MemoryScheduler{
		cfg: cfg, repo: repo, service: service,
		workerID: "memory-worker-" + uuid.NewString(),
	}, nil
}

func (s *MemoryScheduler) Start(parent context.Context) {
	if !s.cfg.Enabled || s.cancel != nil {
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
	scanInterval := maxDuration(time.Minute, s.cfg.Extraction.IdleTimeout/4)
	idleTicker := time.NewTicker(scanInterval)
	consolidationTicker := time.NewTicker(s.cfg.Consolidation.Interval)
	cleanupTicker := time.NewTicker(s.cfg.CleanupInterval)
	defer idleTicker.Stop()
	defer consolidationTicker.Stop()
	defer cleanupTicker.Stop()

	s.scanIdleSessions(ctx)
	s.scanCandidateThresholds(ctx, s.cfg.Consolidation.CandidateThreshold)
	for {
		select {
		case <-ctx.Done():
			return
		case <-idleTicker.C:
			s.scanIdleSessions(ctx)
			s.scanCandidateThresholds(ctx, s.cfg.Consolidation.CandidateThreshold)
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
	ticker := time.NewTicker(s.cfg.WorkerPollInterval)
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
	jobs, err := s.repo.LeaseJobs(
		ctx, s.workerID, time.Now().UTC(), s.cfg.JobLease, 4,
	)
	if err != nil {
		logger.Warnf("memory job lease failed")
		return
	}
	for _, job := range jobs {
		started := time.Now()
		timeout := s.cfg.Extraction.Timeout
		jobContext, cancel := context.WithTimeout(ctx, timeout)
		err := s.service.ProcessJob(jobContext, job)
		cancel()
		s.service.metrics.observeDuration(time.Since(started))
		if err == nil {
			// CompleteJob/FailJob 需要独立 context，因为 jobContext 可能已取消
			completeCtx, cancelComplete := context.WithTimeout(context.Background(), 3*time.Second)
			if completeErr := s.repo.CompleteJob(
				completeCtx, s.workerID, job.ID, time.Now().UTC(),
			); completeErr != nil {
				logger.Warnf("memory job completion lease lost job=%s type=%s", job.ID, job.Type)
			}
			cancelComplete()
			continue
		}
		s.service.metrics.backgroundTaskFailureTotal.Add(1)
		retryDelay := time.Duration(1<<min(job.Attempts-1, 6)) * time.Second
		failCtx, cancelFail := context.WithTimeout(context.Background(), 3*time.Second)
		if failErr := s.repo.FailJob(
			failCtx, s.workerID, job.ID, "memory_job_failed",
			"memory background task failed", time.Now().UTC().Add(retryDelay),
		); failErr != nil {
			logger.Warnf("memory job failure state update lost job=%s type=%s", job.ID, job.Type)
		}
		cancelFail()
		logger.Warnf("memory background task failed job=%s type=%s", job.ID, job.Type)
	}
}

func (s *MemoryScheduler) scanIdleSessions(ctx context.Context) {
	now := time.Now().UTC()
	states, err := s.repo.ListIdleSessions(
		ctx,
		now.Add(-s.cfg.Extraction.IdleTimeout),
		now.Add(-s.cfg.Extraction.MaxSessionAge),
		s.cfg.Extraction.MaxSessionsPerScan,
	)
	if err != nil {
		logger.Warnf("memory idle session scan failed")
		return
	}
	for _, state := range states {
		if !s.sessionCanAutoExtract(state) {
			continue
		}
		scope := domain.Scope{
			TenantID: state.TenantID, UserID: state.UserID, ProjectID: state.ProjectID,
			AgentID: state.AgentID, SessionID: state.SessionID, Scope: domain.ScopeSession,
		}
		if _, err := s.service.EnqueueExtraction(
			ctx, scope, false, false, "idle_timeout",
		); err != nil {
			logger.Warnf("memory idle extraction enqueue failed session=%s", state.SessionID)
		}
	}
}

func (s *MemoryScheduler) sessionCanAutoExtract(state domain.SessionState) bool {
	if !state.GenerateMemories || state.Anonymous || state.Test || state.HealthCheck {
		return false
	}
	if s.cfg.Extraction.ExcludeActiveSessions && state.Active {
		return false
	}
	if s.cfg.Extraction.ExcludeSubagentSessions && state.Subagent {
		return false
	}
	if s.cfg.Extraction.ExcludeEphemeral && state.Ephemeral {
		return false
	}
	return !(s.cfg.DisableGenerationOnExternalContext && state.ExternalContext)
}

func (s *MemoryScheduler) scanCandidateThresholds(ctx context.Context, threshold int) {
	scopes, err := s.repo.PendingCandidateScopes(ctx, threshold, 100)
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
