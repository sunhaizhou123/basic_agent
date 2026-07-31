package hitl

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"
)

const (
	ApprovalStatusPending   = "pending"
	ApprovalStatusApproved  = "approved"
	ApprovalStatusRejected  = "rejected"
	ApprovalStatusSuggested = "suggested"
	ApprovalStatusConsumed  = "consumed"
	ApprovalStatusExpired   = "expired"

	DefaultApprovalTTL = 15 * time.Minute
)

var (
	ErrApprovalNotFound     = errors.New("approval not found")
	ErrInvalidApproval      = errors.New("invalid approval")
	ErrApprovalConflict     = errors.New("approval state conflict")
	ErrNoApprovalCapability = errors.New("no approval capability")
	ErrApprovalRejected     = errors.New("approval rejected")
	ErrApprovalExpired      = errors.New("approval expired")
	ErrApprovalConsumed     = errors.New("approval capability already consumed")
	ErrApprovalMismatch     = errors.New("approval capability does not match tool call")
	ErrApprovalSuggested    = errors.New("approval suggested with feedback")
)

// CallerIdentity is the immutable identity of the caller that initiated a run.
// It is deliberately independent of the approving user's identity.
type CallerIdentity struct {
	UserID    string `json:"user_id"`
	UserName  string `json:"user_name,omitempty"`
	Role      string `json:"role"`
	SessionID string `json:"session_id,omitempty"`
}

func (i CallerIdentity) valid() bool {
	return i.UserID != "" && i.Role != ""
}

// InterruptPayload is the persisted approval record. UserID remains as a
// backwards-compatible JSON field; OwnerID is the authoritative owner.
type InterruptPayload struct {
	ApprovalID     string               `json:"approval_id"`
	RunID          string               `json:"run_id"`
	OwnerID        string               `json:"owner_id"`
	UserID         string               `json:"user_id,omitempty"`
	OriginalCaller CallerIdentity       `json:"original_caller"`
	ThreadID       string               `json:"thread_id"`
	InterruptID    string               `json:"interrupt_id"`
	ToolCallID     string               `json:"tool_call_id,omitempty"`
	Question       string               `json:"question"`
	Presentation   ApprovalPresentation `json:"presentation"`
	ToolName       string               `json:"tool_name"`
	ToolArgs       string               `json:"tool_args"`
	Status         string               `json:"status"`
	Reason         string               `json:"reason,omitempty"`
	DecisionBy     CallerIdentity       `json:"decision_by,omitempty"`
	CreatedAt      int64                `json:"created_at"`
	ExpiresAt      int64                `json:"expires_at"`
	DecisionAt     int64                `json:"decision_at,omitempty"`
	ConsumedAt     int64                `json:"consumed_at,omitempty"`

	// ApprovalMode is the execution-wide permission override active when this
	// interrupt was created. It is carried into the resume context so the
	// same mode applies to subsequent tool calls after recovery.
	ApprovalMode string `json:"approval_mode,omitempty"`

	capabilityHash string
}

// EffectiveOwnerID supports reading records created before OwnerID was added.
func (p *InterruptPayload) EffectiveOwnerID() string {
	if p == nil {
		return ""
	}
	if p.OwnerID != "" {
		return p.OwnerID
	}
	return p.UserID
}

// EffectiveApprovalID supports records created before ApprovalID was split
// from the Eino checkpoint RunID.
func (p *InterruptPayload) EffectiveApprovalID() string {
	if p == nil {
		return ""
	}
	if p.ApprovalID != "" {
		return p.ApprovalID
	}
	return p.RunID
}

func (p *InterruptPayload) normalize(now time.Time) error {
	if p == nil {
		return fmt.Errorf("%w: nil payload", ErrInvalidApproval)
	}
	if p.RunID == "" {
		return fmt.Errorf("%w: run_id is required", ErrInvalidApproval)
	}
	if p.ApprovalID == "" {
		// Legacy records used RunID as both the approval key and Eino
		// checkpoint ID. New callers must generate a distinct ApprovalID.
		p.ApprovalID = p.RunID
	}
	if p.OwnerID == "" {
		p.OwnerID = p.UserID
	}
	if p.UserID == "" {
		p.UserID = p.OwnerID
	}
	if p.OwnerID == "" || p.UserID != p.OwnerID {
		return fmt.Errorf("%w: owner_id is required and must equal user_id", ErrInvalidApproval)
	}
	if p.OriginalCaller.UserID == "" {
		p.OriginalCaller.UserID = p.OwnerID
	}
	if p.OriginalCaller.UserID != p.OwnerID {
		return fmt.Errorf("%w: original caller must be the approval owner", ErrInvalidApproval)
	}
	if p.Status == "" {
		p.Status = ApprovalStatusPending
	}
	if p.CreatedAt == 0 {
		p.CreatedAt = now.Unix()
	}
	if p.ExpiresAt == 0 {
		p.ExpiresAt = now.Add(DefaultApprovalTTL).Unix()
	}
	if p.ToolArgs != "" {
		canonical, err := CanonicalizeToolArgs(p.ToolArgs)
		if err != nil {
			return fmt.Errorf("%w: invalid tool arguments: %v", ErrInvalidApproval, err)
		}
		p.ToolArgs = canonical
	}
	return nil
}

func (p *InterruptPayload) validateBinding(now time.Time) error {
	if err := p.normalize(now); err != nil {
		return err
	}
	switch {
	case !p.OriginalCaller.valid():
		return fmt.Errorf("%w: original caller identity and role are required", ErrInvalidApproval)
	case p.ThreadID == "":
		return fmt.Errorf("%w: thread_id is required", ErrInvalidApproval)
	case p.InterruptID == "":
		return fmt.Errorf("%w: interrupt_id is required", ErrInvalidApproval)
	case p.ToolName == "":
		return fmt.Errorf("%w: tool_name is required", ErrInvalidApproval)
	case p.ToolArgs == "":
		return fmt.Errorf("%w: canonical tool_args are required", ErrInvalidApproval)
	case p.ExpiresAt <= now.Unix():
		return ErrApprovalExpired
	default:
		return nil
	}
}

func clonePayload(p *InterruptPayload) *InterruptPayload {
	if p == nil {
		return nil
	}
	cloned := *p
	return &cloned
}

// ApprovalDecision records the authenticated person making a decision.
type ApprovalDecision struct {
	ApprovalID string
	// RunID is a deprecated alias for ApprovalID kept for older internal tests.
	// New code must use ApprovalID; the payload RunID is only an Eino checkpoint.
	RunID           string
	ExpectedOwnerID string
	Decider         CallerIdentity
	Reason          string
	DecidedAt       time.Time
}

func (d ApprovalDecision) decisionTime() time.Time {
	if d.DecidedAt.IsZero() {
		return time.Now()
	}
	return d.DecidedAt
}

func (d ApprovalDecision) validate() error {
	if d.approvalID() == "" || d.ExpectedOwnerID == "" || !d.Decider.valid() {
		return fmt.Errorf("%w: approval_id, expected owner and authenticated decider are required", ErrInvalidApproval)
	}
	return nil
}

func (d ApprovalDecision) approvalID() string {
	if d.ApprovalID != "" {
		return d.ApprovalID
	}
	// Backwards compatibility: ApprovalDecision.RunID historically meant the
	// approval record key, not necessarily the persisted payload RunID.
	return d.RunID
}

// ApprovalUse describes the exact operation attempting to consume a capability.
type ApprovalUse struct {
	RunID    string
	OwnerID  string
	ToolName string
	ToolArgs string
}

// ApprovalResumeData is passed to the exact Eino interrupt target.
type ApprovalResumeData struct {
	Approved bool   `json:"approved"`
	Reason   string `json:"reason,omitempty"`
	Code     string `json:"code,omitempty"`
}

type capabilityConsumer func(context.Context, string, time.Time) error

// ApprovalCapability can only be created by an ApprovalStore after an atomic
// pending -> approved transition. Its binding fields are intentionally private.
type ApprovalCapability struct {
	approvalID     string
	runID          string
	ownerID        string
	originalCaller CallerIdentity
	threadID       string
	interruptID    string
	toolName       string
	canonicalArgs  string
	expiresAt      time.Time
	token          string
	consume        capabilityConsumer
	used           atomic.Bool
}

func (c *ApprovalCapability) ApprovalID() string             { return c.approvalID }
func (c *ApprovalCapability) RunID() string                  { return c.runID }
func (c *ApprovalCapability) OwnerID() string                { return c.ownerID }
func (c *ApprovalCapability) OriginalCaller() CallerIdentity { return c.originalCaller }
func (c *ApprovalCapability) ThreadID() string               { return c.threadID }
func (c *ApprovalCapability) InterruptID() string            { return c.interruptID }
func (c *ApprovalCapability) ToolName() string               { return c.toolName }
func (c *ApprovalCapability) CanonicalArgs() string          { return c.canonicalArgs }
func (c *ApprovalCapability) ExpiresAt() time.Time           { return c.expiresAt }

func newApprovalCapability(payload *InterruptPayload, token string, consume capabilityConsumer) *ApprovalCapability {
	return &ApprovalCapability{
		approvalID:     payload.EffectiveApprovalID(),
		runID:          payload.RunID,
		ownerID:        payload.EffectiveOwnerID(),
		originalCaller: payload.OriginalCaller,
		threadID:       payload.ThreadID,
		interruptID:    payload.InterruptID,
		toolName:       payload.ToolName,
		canonicalArgs:  payload.ToolArgs,
		expiresAt:      time.Unix(payload.ExpiresAt, 0),
		token:          token,
		consume:        consume,
	}
}

// CanonicalizeToolArgs normalizes one JSON value and rejects trailing data.
func CanonicalizeToolArgs(raw string) (string, error) {
	decoder := json.NewDecoder(bytes.NewBufferString(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return "", errors.New("multiple JSON values")
		}
		return "", err
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(canonical), nil
}

func newCapabilityToken() (string, string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	token := hex.EncodeToString(raw)
	return token, hashCapabilityToken(token), nil
}

// NewApprovalID returns an opaque ID for one approval interruption. It must be
// generated once per interrupt, not once per Agent run.
func NewApprovalID() (string, error) {
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate approval ID: %w", err)
	}
	return "approval_" + hex.EncodeToString(raw), nil
}

func hashCapabilityToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func capabilityHashMatches(token, expectedHash string) bool {
	actual := hashCapabilityToken(token)
	if len(actual) != len(expectedHash) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expectedHash)) == 1
}

// ApprovalStore persists approvals and owns all atomic state transitions.
type ApprovalStore interface {
	SavePayload(ctx context.Context, payload *InterruptPayload) error
	LoadPayload(ctx context.Context, runID string) (*InterruptPayload, error)
	SavePayloadIndexed(ctx context.Context, payload *InterruptPayload) error
	LoadPayloadIndexed(ctx context.Context, runID string) (*InterruptPayload, error)
	ListPending(ctx context.Context) []*InterruptPayload
	ListPendingByUser(ctx context.Context, userID string) []*InterruptPayload
	Approve(ctx context.Context, decision ApprovalDecision) (*ApprovalCapability, error)
	Reject(ctx context.Context, decision ApprovalDecision) (*InterruptPayload, error)
	Suggest(ctx context.Context, decision ApprovalDecision) (*InterruptPayload, error)
}

// InMemoryApprovalStore is deterministic and suitable for tests.
type InMemoryApprovalStore struct {
	store CheckpointStore
	mu    sync.RWMutex
	data  map[string]*InterruptPayload
}

func NewApprovalStore(store CheckpointStore) *InMemoryApprovalStore {
	return &InMemoryApprovalStore{
		store: store,
		data:  make(map[string]*InterruptPayload),
	}
}

func (a *InMemoryApprovalStore) SavePayload(ctx context.Context, payload *InterruptPayload) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	prepared := clonePayload(payload)
	if err := prepared.normalize(time.Now()); err != nil {
		return err
	}
	if prepared.Status != ApprovalStatusPending {
		return fmt.Errorf("%w: use Approve or Reject for decisions", ErrInvalidApproval)
	}
	recordID := prepared.EffectiveApprovalID()
	if current, err := a.loadLocked(ctx, recordID); err != nil {
		return err
	} else if current != nil {
		if current.Status != ApprovalStatusPending {
			return statusError(current.Status)
		}
		return ErrApprovalConflict
	}
	return a.persistLocked(ctx, prepared)
}

func (a *InMemoryApprovalStore) LoadPayload(ctx context.Context, runID string) (*InterruptPayload, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.loadLocked(ctx, runID)
}

func (a *InMemoryApprovalStore) SavePayloadIndexed(ctx context.Context, payload *InterruptPayload) error {
	return a.SavePayload(ctx, payload)
}

func (a *InMemoryApprovalStore) LoadPayloadIndexed(ctx context.Context, runID string) (*InterruptPayload, error) {
	return a.LoadPayload(ctx, runID)
}

func (a *InMemoryApprovalStore) ListPending(ctx context.Context) []*InterruptPayload {
	a.mu.RLock()
	defer a.mu.RUnlock()

	now := time.Now().Unix()
	result := make([]*InterruptPayload, 0)
	for _, payload := range a.data {
		if payload.Status == ApprovalStatusPending && payload.ExpiresAt > now {
			result = append(result, clonePayload(payload))
		}
	}
	return result
}

func (a *InMemoryApprovalStore) ListPendingByUser(ctx context.Context, userID string) []*InterruptPayload {
	a.mu.RLock()
	defer a.mu.RUnlock()

	now := time.Now().Unix()
	result := make([]*InterruptPayload, 0)
	for _, payload := range a.data {
		if payload.Status == ApprovalStatusPending &&
			payload.EffectiveOwnerID() == userID &&
			payload.ExpiresAt > now {
			result = append(result, clonePayload(payload))
		}
	}
	return result
}

func (a *InMemoryApprovalStore) Approve(ctx context.Context, decision ApprovalDecision) (*ApprovalCapability, error) {
	if err := decision.validate(); err != nil {
		return nil, err
	}
	now := decision.decisionTime()

	a.mu.Lock()
	payload, err := a.loadLocked(ctx, decision.approvalID())
	if err != nil {
		a.mu.Unlock()
		return nil, err
	}
	if err := validatePendingDecision(payload, now); err != nil {
		if errors.Is(err, ErrApprovalExpired) && payload != nil && payload.Status == ApprovalStatusPending {
			payload.Status = ApprovalStatusExpired
			_ = a.persistLocked(ctx, payload)
		}
		a.mu.Unlock()
		return nil, err
	}
	if payload.EffectiveOwnerID() != decision.ExpectedOwnerID {
		a.mu.Unlock()
		return nil, ErrApprovalMismatch
	}

	token, tokenHash, err := newCapabilityToken()
	if err != nil {
		a.mu.Unlock()
		return nil, fmt.Errorf("generate approval capability: %w", err)
	}
	payload.Status = ApprovalStatusApproved
	payload.Reason = decision.Reason
	payload.DecisionBy = decision.Decider
	payload.DecisionAt = now.Unix()
	payload.capabilityHash = tokenHash
	if err := a.persistLocked(ctx, payload); err != nil {
		a.mu.Unlock()
		return nil, err
	}
	a.mu.Unlock()

	capability := newApprovalCapability(payload, token, a.consume)
	return capability, nil
}

func (a *InMemoryApprovalStore) Reject(ctx context.Context, decision ApprovalDecision) (*InterruptPayload, error) {
	if err := decision.validate(); err != nil {
		return nil, err
	}
	now := decision.decisionTime()

	a.mu.Lock()
	defer a.mu.Unlock()
	payload, err := a.loadLocked(ctx, decision.approvalID())
	if err != nil {
		return nil, err
	}
	if err := validatePendingDecision(payload, now); err != nil {
		if errors.Is(err, ErrApprovalExpired) && payload != nil && payload.Status == ApprovalStatusPending {
			payload.Status = ApprovalStatusExpired
			_ = a.persistLocked(ctx, payload)
		}
		return nil, err
	}
	if payload.EffectiveOwnerID() != decision.ExpectedOwnerID {
		return nil, ErrApprovalMismatch
	}
	payload.Status = ApprovalStatusRejected
	payload.Reason = decision.Reason
	payload.DecisionBy = decision.Decider
	payload.DecisionAt = now.Unix()
	payload.capabilityHash = ""
	if err := a.persistLocked(ctx, payload); err != nil {
		return nil, err
	}
	return clonePayload(payload), nil
}

// Suggest transitions an approval from pending to suggested (soft rejection
// with feedback). The agent will see the feedback and can re-plan.
func (a *InMemoryApprovalStore) Suggest(ctx context.Context, decision ApprovalDecision) (*InterruptPayload, error) {
	if err := decision.validate(); err != nil {
		return nil, err
	}
	now := decision.decisionTime()

	a.mu.Lock()
	defer a.mu.Unlock()
	payload, err := a.loadLocked(ctx, decision.approvalID())
	if err != nil {
		return nil, err
	}
	if err := validatePendingDecision(payload, now); err != nil {
		if errors.Is(err, ErrApprovalExpired) && payload != nil && payload.Status == ApprovalStatusPending {
			payload.Status = ApprovalStatusExpired
			_ = a.persistLocked(ctx, payload)
		}
		return nil, err
	}
	if payload.EffectiveOwnerID() != decision.ExpectedOwnerID {
		return nil, ErrApprovalMismatch
	}
	payload.Status = ApprovalStatusSuggested
	payload.Reason = decision.Reason
	payload.DecisionBy = decision.Decider
	payload.DecisionAt = now.Unix()
	payload.capabilityHash = ""
	if err := a.persistLocked(ctx, payload); err != nil {
		return nil, err
	}
	return clonePayload(payload), nil
}

func (a *InMemoryApprovalStore) consume(ctx context.Context, token string, now time.Time) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	// The token is random, so scanning an in-memory test store does not expose a
	// user-controlled lookup key and keeps the capability opaque.
	for _, payload := range a.data {
		if payload.capabilityHash == "" || !capabilityHashMatches(token, payload.capabilityHash) {
			continue
		}
		if payload.Status != ApprovalStatusApproved {
			return statusError(payload.Status)
		}
		if payload.ExpiresAt <= now.Unix() {
			payload.Status = ApprovalStatusExpired
			_ = a.persistLocked(ctx, payload)
			return ErrApprovalExpired
		}
		payload.Status = ApprovalStatusConsumed
		payload.ConsumedAt = now.Unix()
		payload.capabilityHash = ""
		return a.persistLocked(ctx, payload)
	}
	return ErrApprovalMismatch
}

func (a *InMemoryApprovalStore) loadLocked(ctx context.Context, runID string) (*InterruptPayload, error) {
	if payload, ok := a.data[runID]; ok {
		return clonePayload(payload), nil
	}
	if a.store == nil {
		return nil, nil
	}
	raw, err := a.store.Load(ctx, runID)
	if err != nil {
		return nil, err
	}
	if raw == nil {
		return nil, nil
	}
	var payload InterruptPayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	if err := payload.normalize(time.Now()); err != nil {
		return nil, err
	}
	a.data[payload.EffectiveApprovalID()] = clonePayload(&payload)
	return clonePayload(&payload), nil
}

func (a *InMemoryApprovalStore) persistLocked(ctx context.Context, payload *InterruptPayload) error {
	stored := clonePayload(payload)
	recordID := stored.EffectiveApprovalID()
	a.data[recordID] = stored
	if a.store == nil {
		return nil
	}
	raw, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	return a.store.Save(ctx, recordID, raw)
}

func validatePendingDecision(payload *InterruptPayload, now time.Time) error {
	if payload == nil {
		return ErrApprovalNotFound
	}
	if payload.Status != ApprovalStatusPending {
		return statusError(payload.Status)
	}
	return payload.validateBinding(now)
}

func statusError(status string) error {
	switch status {
	case ApprovalStatusRejected:
		return ErrApprovalRejected
	case ApprovalStatusExpired:
		return ErrApprovalExpired
	case ApprovalStatusApproved, ApprovalStatusConsumed:
		return ErrApprovalConsumed
	case ApprovalStatusPending:
		return ErrApprovalConflict
	default:
		return fmt.Errorf("%w: unknown status %q", ErrApprovalConflict, status)
	}
}
