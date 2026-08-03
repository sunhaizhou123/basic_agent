package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"basic_agent/internal/logger"
	"basic_agent/internal/memory/config"
	"basic_agent/internal/memory/domain"
	"basic_agent/internal/memory/processing"
	"basic_agent/internal/memory/repository"

	"github.com/google/uuid"
)

type Service struct {
	cfg          config.Config
	repo         repository.Repository
	extractor    processing.MemoryExtractor
	consolidator processing.MemoryConsolidator
	retriever    processing.MemoryRetriever
	builder      *processing.MemoryContextBuilder
	policy       *processing.MemoryPolicy
	sanitizer    *processing.MemorySanitizer
	metrics      *Metrics
	now          func() time.Time
}

func NewService(
	cfg config.Config,
	repo repository.Repository,
	extractor processing.MemoryExtractor,
	consolidator processing.MemoryConsolidator,
	retriever processing.MemoryRetriever,
	builder *processing.MemoryContextBuilder,
	policy *processing.MemoryPolicy,
	sanitizer *processing.MemorySanitizer,
	metrics *Metrics,
) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	if repo == nil || extractor == nil || consolidator == nil || retriever == nil ||
		builder == nil || policy == nil || sanitizer == nil {
		return nil, errors.New("complete memory service dependencies are required")
	}
	if metrics == nil {
		metrics = NewMetrics()
	}
	return &Service{
		cfg: cfg, repo: repo, extractor: extractor,
		consolidator: consolidator, retriever: retriever, builder: builder,
		policy: policy, sanitizer: sanitizer, metrics: metrics, now: time.Now,
	}, nil
}

func (s *Service) Config() config.Config { return s.cfg }

func (s *Service) Metrics() map[string]int64 { return s.metrics.Snapshot() }

func (s *Service) BeginTurn(
	ctx context.Context,
	scope domain.Scope,
	useOverride, generateOverride *bool,
) (domain.SessionState, error) {
	scope.Scope = domain.ScopeSession
	if err := scope.Validate(); err != nil {
		return domain.SessionState{}, err
	}
	userSettings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return domain.SessionState{}, err
	}
	defaultPolicy := domain.SessionMemoryPolicy{
		UseMemories:      userSettings.Enabled && userSettings.UseMemories,
		GenerateMemories: userSettings.Enabled && userSettings.GenerateMemories,
	}
	state, err := s.repo.GetSessionState(ctx, scope, defaultPolicy)
	if err != nil {
		return domain.SessionState{}, err
	}
	state.TenantID = scope.TenantID
	state.UserID = scope.UserID
	state.SessionID = scope.SessionID
	if scope.ProjectID != "" {
		state.ProjectID = scope.ProjectID
	}
	if scope.AgentID != "" {
		state.AgentID = scope.AgentID
	}
	if useOverride != nil {
		state.UseMemories = *useOverride
	}
	if generateOverride != nil {
		state.GenerateMemories = *generateOverride
	}
	now := s.now().UTC()
	state.Active = true
	if state.CreatedAt.IsZero() {
		state.CreatedAt = now
	}
	state.LastActivityAt = now
	if err := s.repo.UpsertSessionState(ctx, state); err != nil {
		return domain.SessionState{}, err
	}
	return state, nil
}

func (s *Service) EndTurn(
	ctx context.Context,
	state domain.SessionState,
	externalContext, archived, explicit, completion bool,
) error {
	now := s.now().UTC()
	state.Active = false
	state.ExternalContext = state.ExternalContext || externalContext
	state.Archived = state.Archived || archived
	state.LastActivityAt = now
	if err := s.repo.UpsertSessionState(ctx, state); err != nil {
		return err
	}
	userSettings, err := s.GetUserSettings(ctx, state.TenantID, state.UserID)
	if err != nil {
		return err
	}
	if !s.cfg.Enabled || !s.cfg.GenerateMemories || !userSettings.Enabled ||
		!userSettings.GenerateMemories || !state.GenerateMemories {
		return nil
	}
	scope := domain.Scope{
		TenantID: state.TenantID, UserID: state.UserID, ProjectID: state.ProjectID,
		AgentID: state.AgentID, SessionID: state.SessionID, Scope: domain.ScopeSession,
	}
	if explicit {
		_, err := s.EnqueueExtraction(ctx, scope, true, true, "explicit_user_intent")
		return err
	}
	if archived || completion {
		_, err := s.EnqueueExtraction(ctx, scope, false, true, "completion_event")
		return err
	}
	return nil
}

func (s *Service) BuildContext(
	ctx context.Context,
	scope domain.Scope,
	query string,
	state domain.SessionState,
) (*processing.MemoryContext, error) {
	userSettings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return nil, err
	}
	if !s.cfg.Enabled || !s.cfg.UseMemories || !userSettings.Enabled ||
		!userSettings.UseMemories || !state.UseMemories {
		return &processing.MemoryContext{}, nil
	}
	ranked, err := s.retriever.Retrieve(ctx, scope, query, s.cfg.Limits.MaxInjectedMemories)
	if err != nil {
		return nil, err
	}
	s.metrics.retrievalTotal.Add(1)
	memoryContext, err := s.builder.Build(ranked)
	if err != nil {
		return nil, err
	}
	if memoryContext.Message == nil {
		return memoryContext, nil
	}
	s.metrics.injectedTotal.Add(int64(len(memoryContext.Memories)))
	s.metrics.injectedTokens.Add(int64(memoryContext.Tokens))
	ids := make([]string, 0, len(memoryContext.Memories))
	for _, item := range memoryContext.Memories {
		ids = append(ids, item.ID)
	}
	go func() {
		touchContext, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := s.repo.TouchUsage(touchContext, scope, ids, s.now().UTC()); err != nil {
			logger.Debugf("memory usage update failed count=%d", len(ids))
		}
	}()
	return memoryContext, nil
}

func (s *Service) EnqueueExtraction(
	ctx context.Context,
	scope domain.Scope,
	explicit, force bool,
	reason string,
) (bool, error) {
	scope.Scope = domain.ScopeSession
	if err := scope.Validate(); err != nil {
		return false, err
	}
	settings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return false, err
	}
	if !s.cfg.Enabled || !s.cfg.GenerateMemories || !settings.Enabled ||
		!settings.GenerateMemories {
		return false, nil
	}
	state, err := s.repo.GetSessionState(ctx, scope, domain.SessionMemoryPolicy{
		UseMemories: s.cfg.UseMemories, GenerateMemories: s.cfg.GenerateMemories,
	})
	if err != nil {
		return false, err
	}
	if !state.GenerateMemories {
		return false, nil
	}
	payload, _ := json.Marshal(extractionJobPayload{
		Explicit: explicit, Force: force, Reason: reason,
	})
	idempotency := fmt.Sprintf(
		"extract:%s:%s:%d:%t",
		scope.TenantID, scope.SessionID, state.LastActivityAt.UnixNano(), explicit,
	)
	return s.repo.EnqueueJob(ctx, domain.Job{
		ID: uuid.NewString(), Type: domain.JobExtract, Scope: scope, Status: domain.JobPending,
		PayloadJSON: string(payload), IdempotencyKey: idempotency,
		MaxAttempts: s.cfg.Extraction.MaxRetries, RunAfter: s.now().UTC(),
	})
}

func (s *Service) EnqueueConsolidation(ctx context.Context, scope domain.Scope, reason string) (bool, error) {
	domain.NormalizeScopePartition(&scope)
	if err := scope.Validate(); err != nil {
		return false, err
	}
	if scope.Scope != domain.ScopeUser {
		return false, errors.New("long-term memory consolidation only supports user scope")
	}
	candidates, err := s.repo.ListPendingCandidates(
		ctx, scope, s.cfg.Consolidation.MaxCandidatesPerRun,
	)
	if err != nil {
		return false, err
	}
	if len(candidates) == 0 {
		return false, nil
	}
	ids := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		ids = append(ids, candidate.ID)
	}
	sort.Strings(ids)
	sum := sha256.Sum256([]byte(strings.Join(ids, ",")))
	payload, _ := json.Marshal(map[string]string{"reason": reason})
	return s.repo.EnqueueJob(ctx, domain.Job{
		ID: uuid.NewString(), Type: domain.JobConsolidate, Scope: scope, Status: domain.JobPending,
		PayloadJSON:    string(payload),
		IdempotencyKey: "consolidate:" + hex.EncodeToString(sum[:]),
		MaxAttempts:    s.cfg.Extraction.MaxRetries, RunAfter: s.now().UTC(),
	})
}

func (s *Service) EnqueueCleanup(ctx context.Context) (bool, error) {
	scope := domain.Scope{TenantID: "_system", UserID: "_system", Scope: domain.ScopeUser}
	window := s.now().UTC().Truncate(s.cfg.CleanupInterval)
	return s.repo.EnqueueJob(ctx, domain.Job{
		ID: uuid.NewString(), Type: domain.JobCleanup, Scope: scope, Status: domain.JobPending,
		PayloadJSON: "{}", IdempotencyKey: "cleanup:" + window.Format(time.RFC3339),
		MaxAttempts: s.cfg.Extraction.MaxRetries, RunAfter: s.now().UTC(),
	})
}

func (s *Service) ProcessJob(ctx context.Context, job domain.Job) error {
	switch job.Type {
	case domain.JobExtract:
		return s.extractSession(ctx, job)
	case domain.JobConsolidate:
		return s.consolidateScope(ctx, job)
	case domain.JobCleanup:
		_, err := s.repo.Cleanup(
			ctx, s.now().UTC(), s.now().UTC().Add(-s.cfg.LowValueUnusedAge),
		)
		return err
	default:
		return fmt.Errorf("unsupported memory job type %q", job.Type)
	}
}

func (s *Service) extractSession(ctx context.Context, job domain.Job) error {
	var payload extractionJobPayload
	if err := json.Unmarshal([]byte(job.PayloadJSON), &payload); err != nil {
		return fmt.Errorf("decode extraction job payload: %w", err)
	}
	session, err := s.repo.LoadExtractionSession(ctx, job.Scope)
	if err != nil {
		return err
	}
	admitted, reason := s.policy.AdmitSessionForTrigger(
		session, payload.Explicit, payload.Force, s.now().UTC(),
	)
	if !admitted {
		logger.Debugf("memory extraction skipped session=%s reason=%s", job.Scope.SessionID, reason)
		return s.repo.MarkSessionExtracted(ctx, job.Scope, s.now().UTC())
	}
	s.metrics.extractionTotal.Add(1)
	raw, err := s.extractor.Extract(ctx, processing.ExtractionRequest{
		Session: *session, Explicit: payload.Explicit,
	})
	if err != nil {
		return err
	}
	accepted, rejected := s.policy.FilterCandidates(
		ctx, session, raw, payload.Explicit, s.now().UTC(),
	)
	s.metrics.candidateTotal.Add(int64(len(accepted)))
	s.metrics.rejectedSensitiveTotal.Add(int64(rejected["sensitive"]))
	s.metrics.rejectedLowValueTotal.Add(int64(
		rejected["low_value"] + rejected["low_confidence"] + rejected["low_importance"],
	))
	if len(accepted) == 0 {
		s.metrics.extractionNoOutputTotal.Add(1)
		if err := s.repo.MarkSessionExtracted(ctx, job.Scope, s.now().UTC()); err != nil {
			return err
		}
		return nil
	}
	if err := s.repo.CreateCandidates(ctx, accepted); err != nil {
		return err
	}
	if err := s.repo.MarkSessionExtracted(ctx, job.Scope, s.now().UTC()); err != nil {
		return err
	}
	if payload.Explicit {
		for _, scope := range distinctCandidateScopes(accepted) {
			if _, err := s.EnqueueConsolidation(ctx, scope, "explicit_user_intent"); err != nil {
				return err
			}
		}
	}
	logger.Infof(
		"memory extraction completed session=%s candidates=%d rejected=%d",
		job.Scope.SessionID, len(accepted), len(raw)-len(accepted),
	)
	return nil
}

func (s *Service) consolidateScope(ctx context.Context, job domain.Job) error {
	candidates, err := s.repo.ListPendingCandidates(
		ctx, job.Scope, min(
			s.cfg.Consolidation.MaxCandidatesPerRun,
			s.cfg.Limits.MaxRawCandidates,
		),
	)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}
	existing, err := s.repo.ListMemories(ctx, domain.MemoryListQuery{
		Scope: domain.Scope{
			TenantID: job.Scope.TenantID, UserID: job.Scope.UserID, Scope: domain.ScopeUser,
		},
		Status: domain.StatusActive,
		Type:   domain.TypeUserPreference,
		Limit: s.cfg.Limits.MaxActiveMemoriesPerUser +
			s.cfg.Consolidation.MaxCandidatesPerRun + 1,
	})
	if err != nil {
		return err
	}
	actions, err := s.consolidator.Consolidate(
		ctx, job.Scope, candidates, existing, s.now().UTC(),
	)
	if err != nil {
		return err
	}
	if err := s.repo.ApplyConsolidation(
		ctx, job.Scope, actions, s.consolidator.ModelName(), job.IdempotencyKey,
	); err != nil {
		return err
	}
	s.metrics.consolidationTotal.Add(1)
	for _, action := range actions {
		switch action.Operation {
		case domain.OperationCreate:
			s.metrics.createdTotal.Add(1)
		case domain.OperationUpdate, domain.OperationMerge:
			s.metrics.updatedTotal.Add(1)
		case domain.OperationSupersede:
			s.metrics.supersededTotal.Add(1)
		}
	}
	logger.Infof(
		"memory consolidation completed tenant=%s user=%s scope=%s operations=%d",
		job.Scope.TenantID, job.Scope.UserID, job.Scope.Scope, len(actions),
	)
	return nil
}

func (s *Service) GetUserSettings(ctx context.Context, tenantID, userID string) (domain.UserMemorySettings, error) {
	defaults := domain.UserMemorySettings{
		TenantID: tenantID, UserID: userID, Enabled: s.cfg.Enabled,
		UseMemories: s.cfg.UseMemories, GenerateMemories: s.cfg.GenerateMemories,
	}
	return s.repo.GetUserSettings(ctx, tenantID, userID, defaults)
}

func (s *Service) UpdateUserSettings(ctx context.Context, settings domain.UserMemorySettings) error {
	return s.repo.UpdateUserSettings(ctx, settings)
}

func (s *Service) GetSessionPolicy(ctx context.Context, scope domain.Scope) (domain.SessionMemoryPolicy, error) {
	settings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return domain.SessionMemoryPolicy{}, err
	}
	scope.Scope = domain.ScopeSession
	state, err := s.repo.GetSessionState(ctx, scope, domain.SessionMemoryPolicy{
		UseMemories:      settings.Enabled && settings.UseMemories,
		GenerateMemories: settings.Enabled && settings.GenerateMemories,
	})
	if err != nil {
		return domain.SessionMemoryPolicy{}, err
	}
	return domain.SessionMemoryPolicy{
		UseMemories: state.UseMemories, GenerateMemories: state.GenerateMemories,
	}, nil
}

func (s *Service) UpdateSessionPolicy(
	ctx context.Context,
	scope domain.Scope,
	policy domain.SessionMemoryPolicy,
) error {
	scope.Scope = domain.ScopeSession
	state, err := s.repo.GetSessionState(ctx, scope, policy)
	if err != nil {
		return err
	}
	state.TenantID = scope.TenantID
	state.UserID = scope.UserID
	state.SessionID = scope.SessionID
	if scope.ProjectID != "" {
		state.ProjectID = scope.ProjectID
	}
	if scope.AgentID != "" {
		state.AgentID = scope.AgentID
	}
	state.UseMemories = policy.UseMemories
	state.GenerateMemories = policy.GenerateMemories
	return s.repo.UpsertSessionState(ctx, state)
}

func (s *Service) ArchiveSession(ctx context.Context, scope domain.Scope, archived bool) error {
	scope.Scope = domain.ScopeSession
	settings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return err
	}
	state, err := s.repo.GetSessionState(ctx, scope, domain.SessionMemoryPolicy{
		UseMemories:      settings.Enabled && settings.UseMemories,
		GenerateMemories: settings.Enabled && settings.GenerateMemories,
	})
	if err != nil {
		return err
	}
	state.TenantID = scope.TenantID
	state.UserID = scope.UserID
	state.SessionID = scope.SessionID
	if scope.ProjectID != "" {
		state.ProjectID = scope.ProjectID
	}
	if scope.AgentID != "" {
		state.AgentID = scope.AgentID
	}
	state.Archived = archived
	state.Active = false
	state.LastActivityAt = s.now().UTC()
	if err := s.repo.UpsertSessionState(ctx, state); err != nil {
		return err
	}
	if archived && s.cfg.Enabled && s.cfg.GenerateMemories && state.GenerateMemories {
		_, err = s.EnqueueExtraction(ctx, scope, false, true, "session_archived")
	}
	return err
}

func (s *Service) List(ctx context.Context, query domain.MemoryListQuery) ([]domain.Memory, error) {
	return s.repo.ListMemories(ctx, query)
}

func (s *Service) Get(ctx context.Context, scope domain.Scope, id string) (*domain.Memory, error) {
	return s.repo.GetMemory(ctx, scope, id)
}

func (s *Service) UpsertExplicit(
	ctx context.Context,
	scope domain.Scope,
	key string,
	memoryType domain.MemoryType,
	content string,
) (*domain.Memory, error) {
	key = strings.TrimSpace(key)
	content = strings.TrimSpace(content)
	if len(key) == 0 || len(key) > 256 {
		return nil, errors.New("memory key is required and must not exceed 256 bytes")
	}
	if len(content) == 0 || len(content) > 64*1024 {
		return nil, errors.New("memory content is required and must not exceed 64 KiB")
	}
	if scope.Scope == "" {
		scope.Scope = domain.ScopeUser
	}
	if scope.Scope != domain.ScopeUser {
		return nil, errors.New("explicit memory only supports user scope")
	}
	if !domain.IsValidMemoryType(memoryType) {
		return nil, errors.New("unsupported memory type")
	}
	if err := s.sanitizer.Validate(ctx, key+"\n"+content); err != nil {
		return nil, err
	}
	return s.repo.UpsertExplicitMemory(ctx, scope, domain.Memory{
		Key: key, Type: memoryType, Content: content, Summary: content,
		Importance: 0.80, Confidence: 1, Origin: domain.OriginExplicit,
	})
}

func (s *Service) Delete(ctx context.Context, scope domain.Scope, id string) error {
	return s.repo.DeleteMemory(ctx, scope, id)
}

func (s *Service) Update(
	ctx context.Context,
	scope domain.Scope,
	id string,
	update domain.MemoryUpdate,
) (*domain.Memory, error) {
	if update.Content != nil {
		if strings.TrimSpace(*update.Content) == "" {
			return nil, errors.New("memory content cannot be empty")
		}
		if len(*update.Content) > 64*1024 {
			return nil, errors.New("memory content must not exceed 64 KiB")
		}
		if err := s.sanitizer.Validate(ctx, *update.Content); err != nil {
			return nil, err
		}
		if update.Summary == nil {
			summary := strings.TrimSpace(*update.Content)
			update.Summary = &summary
		}
	}
	if update.Summary != nil {
		if err := s.sanitizer.Validate(ctx, *update.Summary); err != nil {
			return nil, err
		}
	}
	if update.Status != nil && !domain.IsValidMemoryStatus(*update.Status) {
		return nil, errors.New("invalid memory status")
	}
	return s.repo.UpdateMemory(ctx, scope, id, update)
}

func (s *Service) CleanupNow(ctx context.Context) (int64, error) {
	now := s.now().UTC()
	return s.repo.Cleanup(ctx, now, now.Add(-s.cfg.LowValueUnusedAge))
}

type extractionJobPayload struct {
	Explicit bool   `json:"explicit"`
	Force    bool   `json:"force"`
	Reason   string `json:"reason"`
}

func distinctCandidateScopes(candidates []domain.MemoryCandidate) []domain.Scope {
	byKey := map[string]domain.Scope{}
	for _, candidate := range candidates {
		scope := candidate.ScopeKey()
		key := strings.Join([]string{
			scope.TenantID, scope.UserID, scope.ProjectID, scope.AgentID,
			scope.SessionID, string(scope.Scope),
		}, "\x1f")
		byKey[key] = scope
	}
	keys := make([]string, 0, len(byKey))
	for key := range byKey {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	result := make([]domain.Scope, 0, len(keys))
	for _, key := range keys {
		result = append(result, byKey[key])
	}
	return result
}
