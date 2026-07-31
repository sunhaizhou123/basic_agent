package memory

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

	"github.com/google/uuid"
)

type Service struct {
	config       Config
	repository   Repository
	extractor    MemoryExtractor
	consolidator MemoryConsolidator
	retriever    MemoryRetriever
	builder      *MemoryContextBuilder
	policy       *MemoryPolicy
	sanitizer    *MemorySanitizer
	metrics      *Metrics
	now          func() time.Time
}

func NewService(
	config Config,
	repository Repository,
	extractor MemoryExtractor,
	consolidator MemoryConsolidator,
	retriever MemoryRetriever,
	builder *MemoryContextBuilder,
	policy *MemoryPolicy,
	sanitizer *MemorySanitizer,
	metrics *Metrics,
) (*Service, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	if repository == nil || extractor == nil || consolidator == nil || retriever == nil ||
		builder == nil || policy == nil || sanitizer == nil {
		return nil, errors.New("complete memory service dependencies are required")
	}
	if metrics == nil {
		metrics = NewMetrics()
	}
	return &Service{
		config: config, repository: repository, extractor: extractor,
		consolidator: consolidator, retriever: retriever, builder: builder,
		policy: policy, sanitizer: sanitizer, metrics: metrics, now: time.Now,
	}, nil
}

func (s *Service) Config() Config { return s.config }

func (s *Service) Metrics() map[string]int64 { return s.metrics.Snapshot() }

func (s *Service) BeginTurn(
	ctx context.Context,
	scope Scope,
	useOverride, generateOverride *bool,
) (SessionState, error) {
	scope.Scope = ScopeSession
	if err := scope.Validate(); err != nil {
		return SessionState{}, err
	}
	userSettings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return SessionState{}, err
	}
	defaultPolicy := SessionMemoryPolicy{
		UseMemories:      userSettings.Enabled && userSettings.UseMemories,
		GenerateMemories: userSettings.Enabled && userSettings.GenerateMemories,
	}
	state, err := s.repository.GetSessionState(ctx, scope, defaultPolicy)
	if err != nil {
		return SessionState{}, err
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
	if err := s.repository.UpsertSessionState(ctx, state); err != nil {
		return SessionState{}, err
	}
	return state, nil
}

func (s *Service) EndTurn(
	ctx context.Context,
	state SessionState,
	externalContext, archived, explicit, completion bool,
) error {
	now := s.now().UTC()
	state.Active = false
	state.ExternalContext = state.ExternalContext || externalContext
	state.Archived = state.Archived || archived
	state.LastActivityAt = now
	if err := s.repository.UpsertSessionState(ctx, state); err != nil {
		return err
	}
	userSettings, err := s.GetUserSettings(ctx, state.TenantID, state.UserID)
	if err != nil {
		return err
	}
	if !s.config.Enabled || !s.config.GenerateMemories || !userSettings.Enabled ||
		!userSettings.GenerateMemories || !state.GenerateMemories {
		return nil
	}
	scope := Scope{
		TenantID: state.TenantID, UserID: state.UserID, ProjectID: state.ProjectID,
		AgentID: state.AgentID, SessionID: state.SessionID, Scope: ScopeSession,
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
	scope Scope,
	query string,
	state SessionState,
) (*MemoryContext, error) {
	userSettings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return nil, err
	}
	if !s.config.Enabled || !s.config.UseMemories || !userSettings.Enabled ||
		!userSettings.UseMemories || !state.UseMemories {
		return &MemoryContext{}, nil
	}
	ranked, err := s.retriever.Retrieve(ctx, scope, query, s.config.Limits.MaxInjectedMemories)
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
		if err := s.repository.TouchUsage(touchContext, scope, ids, s.now().UTC()); err != nil {
			logger.Debugf("memory usage update failed count=%d", len(ids))
		}
	}()
	return memoryContext, nil
}

func (s *Service) EnqueueExtraction(
	ctx context.Context,
	scope Scope,
	explicit, force bool,
	reason string,
) (bool, error) {
	scope.Scope = ScopeSession
	if err := scope.Validate(); err != nil {
		return false, err
	}
	settings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return false, err
	}
	if !s.config.Enabled || !s.config.GenerateMemories || !settings.Enabled ||
		!settings.GenerateMemories {
		return false, nil
	}
	state, err := s.repository.GetSessionState(ctx, scope, SessionMemoryPolicy{
		UseMemories: s.config.UseMemories, GenerateMemories: s.config.GenerateMemories,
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
	return s.repository.EnqueueJob(ctx, Job{
		ID: uuid.NewString(), Type: JobExtract, Scope: scope, Status: JobPending,
		PayloadJSON: string(payload), IdempotencyKey: idempotency,
		MaxAttempts: s.config.Extraction.MaxRetries, RunAfter: s.now().UTC(),
	})
}

func (s *Service) EnqueueConsolidation(ctx context.Context, scope Scope, reason string) (bool, error) {
	normalizeScopePartition(&scope)
	if err := scope.Validate(); err != nil {
		return false, err
	}
	if scope.Scope != ScopeUser {
		return false, errors.New("long-term memory consolidation only supports user scope")
	}
	candidates, err := s.repository.ListPendingCandidates(
		ctx, scope, s.config.Consolidation.MaxCandidatesPerRun,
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
	return s.repository.EnqueueJob(ctx, Job{
		ID: uuid.NewString(), Type: JobConsolidate, Scope: scope, Status: JobPending,
		PayloadJSON:    string(payload),
		IdempotencyKey: "consolidate:" + hex.EncodeToString(sum[:]),
		MaxAttempts:    s.config.Extraction.MaxRetries, RunAfter: s.now().UTC(),
	})
}

func (s *Service) EnqueueCleanup(ctx context.Context) (bool, error) {
	scope := Scope{TenantID: "_system", UserID: "_system", Scope: ScopeUser}
	window := s.now().UTC().Truncate(s.config.CleanupInterval)
	return s.repository.EnqueueJob(ctx, Job{
		ID: uuid.NewString(), Type: JobCleanup, Scope: scope, Status: JobPending,
		PayloadJSON: "{}", IdempotencyKey: "cleanup:" + window.Format(time.RFC3339),
		MaxAttempts: s.config.Extraction.MaxRetries, RunAfter: s.now().UTC(),
	})
}

func (s *Service) ProcessJob(ctx context.Context, job Job) error {
	switch job.Type {
	case JobExtract:
		return s.extractSession(ctx, job)
	case JobConsolidate:
		return s.consolidateScope(ctx, job)
	case JobCleanup:
		_, err := s.repository.Cleanup(
			ctx, s.now().UTC(), s.now().UTC().Add(-s.config.LowValueUnusedAge),
		)
		return err
	default:
		return fmt.Errorf("unsupported memory job type %q", job.Type)
	}
}

func (s *Service) extractSession(ctx context.Context, job Job) error {
	var payload extractionJobPayload
	if err := json.Unmarshal([]byte(job.PayloadJSON), &payload); err != nil {
		return fmt.Errorf("decode extraction job payload: %w", err)
	}
	session, err := s.repository.LoadExtractionSession(ctx, job.Scope)
	if err != nil {
		return err
	}
	admitted, reason := s.policy.AdmitSessionForTrigger(
		session, payload.Explicit, payload.Force, s.now().UTC(),
	)
	if !admitted {
		logger.Infof("memory extraction skipped session=%s reason=%s", job.Scope.SessionID, reason)
		return s.repository.MarkSessionExtracted(ctx, job.Scope, s.now().UTC())
	}
	s.metrics.extractionTotal.Add(1)
	raw, err := s.extractor.Extract(ctx, ExtractionRequest{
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
		if err := s.repository.MarkSessionExtracted(ctx, job.Scope, s.now().UTC()); err != nil {
			return err
		}
		return nil
	}
	if err := s.repository.CreateCandidates(ctx, accepted); err != nil {
		return err
	}
	if err := s.repository.MarkSessionExtracted(ctx, job.Scope, s.now().UTC()); err != nil {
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

func (s *Service) consolidateScope(ctx context.Context, job Job) error {
	candidates, err := s.repository.ListPendingCandidates(
		ctx, job.Scope, min(
			s.config.Consolidation.MaxCandidatesPerRun,
			s.config.Limits.MaxRawCandidates,
		),
	)
	if err != nil {
		return err
	}
	if len(candidates) == 0 {
		return nil
	}
	existing, err := s.repository.ListMemories(ctx, MemoryListQuery{
		Scope: Scope{
			TenantID: job.Scope.TenantID, UserID: job.Scope.UserID, Scope: ScopeUser,
		},
		Status: StatusActive,
		Type:   TypeUserPreference,
		Limit: s.config.Limits.MaxActiveMemoriesPerUser +
			s.config.Consolidation.MaxCandidatesPerRun + 1,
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
	if err := s.repository.ApplyConsolidation(
		ctx, job.Scope, actions, s.consolidator.ModelName(), job.IdempotencyKey,
	); err != nil {
		return err
	}
	s.metrics.consolidationTotal.Add(1)
	for _, action := range actions {
		switch action.Operation {
		case OperationCreate:
			s.metrics.createdTotal.Add(1)
		case OperationUpdate, OperationMerge:
			s.metrics.updatedTotal.Add(1)
		case OperationSupersede:
			s.metrics.supersededTotal.Add(1)
		}
	}
	logger.Infof(
		"memory consolidation completed tenant=%s user=%s scope=%s operations=%d",
		job.Scope.TenantID, job.Scope.UserID, job.Scope.Scope, len(actions),
	)
	return nil
}

func (s *Service) GetUserSettings(ctx context.Context, tenantID, userID string) (UserMemorySettings, error) {
	defaults := UserMemorySettings{
		TenantID: tenantID, UserID: userID, Enabled: s.config.Enabled,
		UseMemories: s.config.UseMemories, GenerateMemories: s.config.GenerateMemories,
	}
	return s.repository.GetUserSettings(ctx, tenantID, userID, defaults)
}

func (s *Service) UpdateUserSettings(ctx context.Context, settings UserMemorySettings) error {
	return s.repository.UpdateUserSettings(ctx, settings)
}

func (s *Service) GetSessionPolicy(ctx context.Context, scope Scope) (SessionMemoryPolicy, error) {
	settings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return SessionMemoryPolicy{}, err
	}
	scope.Scope = ScopeSession
	state, err := s.repository.GetSessionState(ctx, scope, SessionMemoryPolicy{
		UseMemories:      settings.Enabled && settings.UseMemories,
		GenerateMemories: settings.Enabled && settings.GenerateMemories,
	})
	if err != nil {
		return SessionMemoryPolicy{}, err
	}
	return SessionMemoryPolicy{
		UseMemories: state.UseMemories, GenerateMemories: state.GenerateMemories,
	}, nil
}

func (s *Service) UpdateSessionPolicy(
	ctx context.Context,
	scope Scope,
	policy SessionMemoryPolicy,
) error {
	scope.Scope = ScopeSession
	state, err := s.repository.GetSessionState(ctx, scope, policy)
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
	return s.repository.UpsertSessionState(ctx, state)
}

func (s *Service) ArchiveSession(ctx context.Context, scope Scope, archived bool) error {
	scope.Scope = ScopeSession
	settings, err := s.GetUserSettings(ctx, scope.TenantID, scope.UserID)
	if err != nil {
		return err
	}
	state, err := s.repository.GetSessionState(ctx, scope, SessionMemoryPolicy{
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
	if err := s.repository.UpsertSessionState(ctx, state); err != nil {
		return err
	}
	if archived && s.config.Enabled && s.config.GenerateMemories && state.GenerateMemories {
		_, err = s.EnqueueExtraction(ctx, scope, false, true, "session_archived")
	}
	return err
}

func (s *Service) List(ctx context.Context, query MemoryListQuery) ([]Memory, error) {
	return s.repository.ListMemories(ctx, query)
}

func (s *Service) Get(ctx context.Context, scope Scope, id string) (*Memory, error) {
	return s.repository.GetMemory(ctx, scope, id)
}

func (s *Service) UpsertExplicit(
	ctx context.Context,
	scope Scope,
	key string,
	memoryType MemoryType,
	content string,
) (*Memory, error) {
	key = strings.TrimSpace(key)
	content = strings.TrimSpace(content)
	if len(key) == 0 || len(key) > 256 {
		return nil, errors.New("memory key is required and must not exceed 256 bytes")
	}
	if len(content) == 0 || len(content) > 64*1024 {
		return nil, errors.New("memory content is required and must not exceed 64 KiB")
	}
	if scope.Scope == "" {
		scope.Scope = ScopeUser
	}
	if scope.Scope != ScopeUser {
		return nil, errors.New("explicit memory only supports user scope")
	}
	if !IsValidMemoryType(memoryType) {
		return nil, errors.New("unsupported memory type")
	}
	if err := s.sanitizer.Validate(ctx, key+"\n"+content); err != nil {
		return nil, err
	}
	return s.repository.UpsertExplicitMemory(ctx, scope, Memory{
		Key: key, Type: memoryType, Content: content, Summary: content,
		Importance: 0.80, Confidence: 1, Origin: OriginExplicit,
	})
}

func (s *Service) Delete(ctx context.Context, scope Scope, id string) error {
	return s.repository.DeleteMemory(ctx, scope, id)
}

func (s *Service) Update(
	ctx context.Context,
	scope Scope,
	id string,
	update MemoryUpdate,
) (*Memory, error) {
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
	if update.Status != nil && !IsValidMemoryStatus(*update.Status) {
		return nil, errors.New("invalid memory status")
	}
	return s.repository.UpdateMemory(ctx, scope, id, update)
}

func (s *Service) CleanupNow(ctx context.Context) (int64, error) {
	now := s.now().UTC()
	return s.repository.Cleanup(ctx, now, now.Add(-s.config.LowValueUnusedAge))
}

type extractionJobPayload struct {
	Explicit bool   `json:"explicit"`
	Force    bool   `json:"force"`
	Reason   string `json:"reason"`
}

func distinctCandidateScopes(candidates []MemoryCandidate) []Scope {
	byKey := map[string]Scope{}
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
	result := make([]Scope, 0, len(keys))
	for _, key := range keys {
		result = append(result, byKey[key])
	}
	return result
}
