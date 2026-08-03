package hitl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"basic_agent/internal/logger"

	"github.com/cloudwego/eino/compose"
)

// PendingApprovalRequest is a side-channel copy of the exact tool call that
// caused an Eino interrupt. The HTTP layer must persist these fields together
// with the interrupt context ID emitted by Eino.
type PendingApprovalRequest struct {
	ApprovalID   string               `json:"approval_id"`
	Description  string               `json:"description"`
	Presentation ApprovalPresentation `json:"presentation"`
	ToolName     string               `json:"tool_name"`
	ToolArgs     string               `json:"tool_args"`
	ToolCallID   string               `json:"tool_call_id,omitempty"`
}

var pendingApprovals sync.Map // key: runID + NUL + toolCallID, value: PendingApprovalRequest


type runIDKey struct{}
type approvalCapabilityKey struct{}
type approvalRejectionKey struct{}
type approvalSuggestionKey struct{}

func WithRunID(ctx context.Context, runID string) context.Context {
	return context.WithValue(ctx, runIDKey{}, runID)
}

func GetRunID(ctx context.Context) string {
	v, _ := ctx.Value(runIDKey{}).(string)
	return v
}

// SetPendingApproval records the exact tool call before interrupting.
func SetPendingApproval(runID string, request PendingApprovalRequest) error {
	if runID == "" || request.ToolName == "" || request.ToolArgs == "" {
		return fmt.Errorf("%w: run, tool and arguments are required", ErrInvalidApproval)
	}
	canonical, err := CanonicalizeToolArgs(request.ToolArgs)
	if err != nil {
		return fmt.Errorf("%w: invalid tool arguments: %v", ErrInvalidApproval, err)
	}
	request.ToolArgs = canonical
	pendingApprovals.Store(pendingApprovalKey(runID, request.ToolCallID), request)
	return nil
}

// TakePendingApproval is a compatibility fallback that removes the first
// request for a run. Prefer TakePendingApprovalForToolCall.
func TakePendingApproval(runID string) (PendingApprovalRequest, bool) {
	prefix := runID + "\x00"
	var matchedKey string
	var matched PendingApprovalRequest
	pendingApprovals.Range(func(key, value any) bool {
		keyString, ok := key.(string)
		if !ok || !strings.HasPrefix(keyString, prefix) {
			return true
		}
		matchedKey = keyString
		matched, ok = value.(PendingApprovalRequest)
		return false
	})
	if matchedKey == "" {
		return PendingApprovalRequest{}, false
	}
	// Atomic delete: only one caller wins
	if _, loaded := pendingApprovals.LoadAndDelete(matchedKey); !loaded {
		return PendingApprovalRequest{}, false
	}
	return matched, true
}

func TakePendingApprovalForToolCall(runID, toolCallID string) (PendingApprovalRequest, bool) {
	value, ok := pendingApprovals.LoadAndDelete(pendingApprovalKey(runID, toolCallID))
	if !ok {
		return PendingApprovalRequest{}, false
	}
	request, ok := value.(PendingApprovalRequest)
	return request, ok
}

// CleanupPendingApprovalsForRun removes all pending approval entries for a
// specific run. Called after a resume completes to prevent orphaned entries
// from accumulating in the global map.
func CleanupPendingApprovalsForRun(runID string) {
	if runID == "" {
		return
	}
	prefix := runID + "\x00"
	pendingApprovals.Range(func(key, value any) bool {
		keyString, ok := key.(string)
		if ok && strings.HasPrefix(keyString, prefix) {
			pendingApprovals.Delete(key)
		}
		return true
	})
}

func pendingApprovalKey(runID, toolCallID string) string {
	return runID + "\x00" + toolCallID
}

// ApprovalRequestFromInterruptInfo reconstructs a typed request from Eino's
// InterruptCtx.Info. JSON fallback supports gob/map representations while
// keeping the returned arguments canonical.
func ApprovalRequestFromInterruptInfo(info any) (PendingApprovalRequest, bool) {
	var request PendingApprovalRequest
	switch value := info.(type) {
	case PendingApprovalRequest:
		request = value
	case *PendingApprovalRequest:
		if value == nil {
			return PendingApprovalRequest{}, false
		}
		request = *value
	default:
		raw, err := json.Marshal(value)
		if err != nil || json.Unmarshal(raw, &request) != nil {
			return PendingApprovalRequest{}, false
		}
	}
	if request.ApprovalID == "" ||
		request.ToolName == "" ||
		request.ToolArgs == "" {
		return PendingApprovalRequest{}, false
	}
	canonical, err := CanonicalizeToolArgs(request.ToolArgs)
	if err != nil {
		return PendingApprovalRequest{}, false
	}
	request.ToolArgs = canonical
	return request, true
}

// WithApprovalCapability installs a capability issued by ApprovalStore.Approve.
func WithApprovalCapability(ctx context.Context, capability *ApprovalCapability) context.Context {
	if capability == nil {
		return ctx
	}
	return context.WithValue(ctx, approvalCapabilityKey{}, capability)
}

type rejectionOutcome struct {
	runID         string
	ownerID       string
	toolName      string
	canonicalArgs string
	expiresAt     time.Time
	used          atomic.Bool
}

// WithApprovalRejection records an explicit rejection in a targeted resume
// context. ConsumeApprovalCapability returns ErrApprovalRejected for the exact
// call, allowing an executor to return an approval_rejected ToolResult without
// ever invoking the raw tool.
func WithApprovalRejection(ctx context.Context, payload *InterruptPayload) context.Context {
	if payload == nil {
		return ctx
	}
	outcome := &rejectionOutcome{
		runID:         payload.RunID,
		ownerID:       payload.EffectiveOwnerID(),
		toolName:      payload.ToolName,
		canonicalArgs: payload.ToolArgs,
		expiresAt:     time.Unix(payload.ExpiresAt, 0),
	}
	return context.WithValue(ctx, approvalRejectionKey{}, outcome)
}

type suggestionOutcome struct {
	runID         string
	ownerID       string
	toolName      string
	canonicalArgs string
	feedback      string
	expiresAt     time.Time
	used          atomic.Bool
}

// WithApprovalSuggestion records a soft rejection with user feedback in a
// targeted resume context. ConsumeApprovalCapability returns
// ErrApprovalSuggested for the exact call, allowing the agent to re-plan.
func WithApprovalSuggestion(ctx context.Context, payload *InterruptPayload, feedback string) context.Context {
	if payload == nil {
		return ctx
	}
	outcome := &suggestionOutcome{
		runID:         payload.RunID,
		ownerID:       payload.EffectiveOwnerID(),
		toolName:      payload.ToolName,
		canonicalArgs: payload.ToolArgs,
		feedback:      feedback,
		expiresAt:     time.Unix(payload.ExpiresAt, 0),
	}
	return context.WithValue(ctx, approvalSuggestionKey{}, outcome)
}

// GetSuggestionFeedback extracts the suggestion feedback text from context.
// Returns empty string if no suggestion is present.
func GetSuggestionFeedback(ctx context.Context) string {
	if suggested, ok := ctx.Value(approvalSuggestionKey{}).(*suggestionOutcome); ok && suggested != nil {
		return suggested.feedback
	}
	return ""
}

// ConsumeApprovalCapability validates and atomically consumes the capability
// for one exact tool invocation.
func ConsumeApprovalCapability(ctx context.Context, use ApprovalUse) error {
	return consumeApprovalCapabilityAt(ctx, use, time.Now())
}

func consumeApprovalCapabilityAt(ctx context.Context, use ApprovalUse, now time.Time) error {
	canonical, err := validateApprovalUse(use)
	if err != nil {
		return err
	}

	// Suggestion takes priority: soft rejection with feedback for the agent to re-plan.
	if suggested, ok := ctx.Value(approvalSuggestionKey{}).(*suggestionOutcome); ok && suggested != nil {
		if suggested.used.Load() {
			if err := matchApprovalUse(
				use,
				canonical,
				suggested.runID,
				suggested.ownerID,
				suggested.toolName,
				suggested.canonicalArgs,
			); err == nil {
				return ErrApprovalSuggested
			}
			// Used suggestion doesn't match this tool call — fall through to
			// check rejection/capability layers instead of returning a
			// terminal ErrNoApprovalCapability that blocks a new interrupt.
		} else if err := matchApprovalUse(
			use,
			canonical,
			suggested.runID,
			suggested.ownerID,
			suggested.toolName,
			suggested.canonicalArgs,
		); err == nil {
			// Suggestion matches this tool call
			if !suggested.expiresAt.After(now) {
				return ErrApprovalExpired
			}
			if !suggested.used.CompareAndSwap(false, true) {
				return ErrApprovalConsumed
			}
			return ErrApprovalSuggested
		}
		// Suggestion doesn't match — fall through to rejection/capability
	}

	if rejected, ok := ctx.Value(approvalRejectionKey{}).(*rejectionOutcome); ok && rejected != nil {
		if rejected.used.Load() {
			if err := matchApprovalUse(
				use,
				canonical,
				rejected.runID,
				rejected.ownerID,
				rejected.toolName,
				rejected.canonicalArgs,
			); err == nil {
				return ErrApprovalRejected
			}
			// Used rejection doesn't match — fall through to capability layer
		} else if err := matchApprovalUse(
			use,
			canonical,
			rejected.runID,
			rejected.ownerID,
			rejected.toolName,
			rejected.canonicalArgs,
		); err == nil {
			// Rejection matches this tool call
			if !rejected.expiresAt.After(now) {
				return ErrApprovalExpired
			}
			if !rejected.used.CompareAndSwap(false, true) {
				return ErrApprovalConsumed
			}
			return ErrApprovalRejected
		}
		// Rejection doesn't match — fall through to capability
	}

	capability, ok := ctx.Value(approvalCapabilityKey{}).(*ApprovalCapability)
	if !ok || capability == nil {
		return ErrNoApprovalCapability
	}
	if capability.used.Load() {
		if err := matchApprovalUse(
			use,
			canonical,
			capability.runID,
			capability.ownerID,
			capability.toolName,
			capability.canonicalArgs,
		); err == nil {
			return ErrApprovalConsumed
		}
		// A consumed capability is no longer applicable to a distinct tool
		// call. That call must create its own approval instead of inheriting or
		// being permanently blocked by the old capability.
		return ErrNoApprovalCapability
	}
	if err := matchApprovalUse(
		use,
		canonical,
		capability.runID,
		capability.ownerID,
		capability.toolName,
		capability.canonicalArgs,
	); err != nil {
		// The existing approval doesn't match this tool call. Return
		// ErrNoApprovalCapability (non-terminal) so the executor can
		// create a fresh interrupt for this tool instead of permanently
		// blocking it with a terminal ErrApprovalMismatch.
		return ErrNoApprovalCapability
	}
	if !capability.expiresAt.After(now) {
		// Mark in-memory as used to prevent double-check, but do NOT persist
		// as "consumed" — the tool was never executed, only the approval expired.
		capability.used.Store(true)
		return ErrApprovalExpired
	}
	if !capability.used.CompareAndSwap(false, true) {
		return ErrApprovalConsumed
	}
	if capability.consume == nil {
		return fmt.Errorf("%w: capability has no persistent consumer", ErrApprovalMismatch)
	}
	if err := capability.consume(ctx, capability.token, now); err != nil {
		// The local CAS deliberately remains consumed when persistence fails.
		// Retrying a dangerous operation after an uncertain transition is unsafe.
		return err
	}
	return nil
}

func validateApprovalUse(use ApprovalUse) (string, error) {
	if use.RunID == "" || use.OwnerID == "" || use.ToolName == "" || use.ToolArgs == "" {
		return "", fmt.Errorf("%w: run, owner, tool and arguments are required", ErrApprovalMismatch)
	}
	canonical, err := CanonicalizeToolArgs(use.ToolArgs)
	if err != nil {
		return "", fmt.Errorf("%w: invalid tool arguments: %v", ErrApprovalMismatch, err)
	}
	return canonical, nil
}

func matchApprovalUse(
	use ApprovalUse,
	canonicalArgs string,
	runID string,
	ownerID string,
	toolName string,
	expectedArgs string,
) error {
	if use.RunID != runID ||
		use.OwnerID != ownerID ||
		use.ToolName != toolName ||
		canonicalArgs != expectedArgs {
		return ErrApprovalMismatch
	}
	return nil
}

// InterruptForToolApproval records a bound request and creates a stateful
// interruption. The caller must persist Eino's emitted interrupt context ID.
func InterruptForToolApproval(ctx context.Context, request PendingApprovalRequest) error {
	runID := GetRunID(ctx)
	if request.ToolCallID == "" {
		request.ToolCallID = compose.GetToolCallID(ctx)
	}
	if request.ApprovalID == "" {
		approvalID, err := NewApprovalID()
		if err != nil {
			return err
		}
		request.ApprovalID = approvalID
	}
	logger.Debugf("[InterruptForToolApproval] runID=%q tool=%s toolCallID=%q approvalID=%s", runID, request.ToolName, request.ToolCallID, request.ApprovalID)
	if err := SetPendingApproval(runID, request); err != nil {
		logger.Warnf("[InterruptForToolApproval] SetPendingApproval failed: %v", err)
		return err
	}
	return compose.StatefulInterrupt(ctx, request, request)
}

func InterruptForInput(ctx context.Context, question string, options []string) error {
	payload := question
	if len(options) > 0 {
		payload = question + " 选项: " + strings.Join(options, ", ")
	}
	return compose.Interrupt(ctx, payload)
}

// IsTerminalApprovalError tells an executor whether a failure must not create a
// replacement approval request.
func IsTerminalApprovalError(err error) bool {
	return errors.Is(err, ErrApprovalRejected) ||
		errors.Is(err, ErrApprovalExpired) ||
		errors.Is(err, ErrApprovalConsumed) ||
		errors.Is(err, ErrApprovalMismatch)
}
