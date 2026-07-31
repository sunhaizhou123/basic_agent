package agent

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"

	"basic_agent/internal/auth"
	"basic_agent/internal/hitl"
	"basic_agent/internal/logger"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

const defaultToolTimeout = 30 * time.Second
const defaultMaxDelegationConcurrency = 16

type ToolError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type ToolResultMetadata struct {
	Tool       string `json:"tool"`
	Phase      string `json:"phase"`
	Trusted    bool   `json:"trusted"`
	DurationMS int64  `json:"duration_ms,omitempty"`
}

// ToolResult is the only result shape produced by ToolExecutor. Tool output is
// marked untrusted because model-visible data is not an instruction channel.
type ToolResult struct {
	Content  string             `json:"content,omitempty"`
	Error    *ToolError         `json:"error,omitempty"`
	Metadata ToolResultMetadata `json:"metadata"`
}

func (r ToolResult) Failed() bool {
	return r.Error != nil
}

func (r ToolResult) ModelContent() (string, error) {
	encoded, err := json.Marshal(r)
	if err != nil {
		return "", fmt.Errorf("encode tool result: %w", err)
	}
	return string(encoded), nil
}

type ToolExecutionCall struct {
	Name      string
	Arguments string
	Timeout   time.Duration
}

type PermissionDecision string

const (
	PermissionAllow PermissionDecision = "allow"
	PermissionAsk   PermissionDecision = "ask"
	PermissionDeny  PermissionDecision = "deny"
)

// ApprovalMode overrides the default permission decision logic for an entire
// Agent execution. An empty mode means "use the default evaluator logic".
type ApprovalMode string

const (
	ApprovalModePlan        ApprovalMode = "plan"
	ApprovalModeAcceptEdits ApprovalMode = "accept_edits"
	ApprovalModeAuto        ApprovalMode = "auto"
)

type approvalModeKey struct{}

// WithApprovalMode injects an execution-wide permission override into the
// context. A zero-value mode falls back to the default evaluator logic.
func WithApprovalMode(ctx context.Context, mode ApprovalMode) context.Context {
	if mode == "" {
		return ctx
	}
	return context.WithValue(ctx, approvalModeKey{}, mode)
}

// GetApprovalMode returns the mode stored in ctx, or an empty string when no
// mode override is set.
func GetApprovalMode(ctx context.Context) ApprovalMode {
	mode, _ := ctx.Value(approvalModeKey{}).(ApprovalMode)
	return mode
}

type PermissionRequest struct {
	Identity  *auth.AuthContext
	ToolName  string
	Arguments string
	Metadata  ToolMeta
}

type PermissionEvaluation struct {
	Decision PermissionDecision
	Reason   string
}

type PermissionEvaluator interface {
	Evaluate(context.Context, PermissionRequest) (PermissionEvaluation, error)
}

type DefaultPermissionEvaluator struct{}

func (DefaultPermissionEvaluator) Evaluate(ctx context.Context, request PermissionRequest) (PermissionEvaluation, error) {
	meta := request.Metadata
	if err := validateToolMeta(meta); err != nil {
		return PermissionEvaluation{Decision: PermissionDeny, Reason: err.Error()}, nil
	}

	mode := GetApprovalMode(ctx)
	switch mode {
	case ApprovalModePlan:
		if meta.ReadOnly {
			return PermissionEvaluation{Decision: PermissionAllow, Reason: "plan mode: read-only operation"}, nil
		}
		return PermissionEvaluation{Decision: PermissionDeny,
			Reason: "当前处于计划(plan)模式，不允许执行修改操作。如需修改代码或执行命令，请切换到 accept_edits 或 auto 模式。"}, nil

	case ApprovalModeAcceptEdits:
		if meta.ReadOnly {
			return PermissionEvaluation{Decision: PermissionAllow, Reason: "read-only operation"}, nil
		}
		return PermissionEvaluation{Decision: PermissionAsk, Reason: "accept_edits: modification requires approval"}, nil

	case ApprovalModeAuto:
		return PermissionEvaluation{Decision: PermissionAllow, Reason: "auto mode: all operations allowed"}, nil
	}

	if meta.ReadOnly {
		return PermissionEvaluation{Decision: PermissionAllow, Reason: "read-only operation"}, nil
	}
	if meta.SafeWrite {
		return PermissionEvaluation{Decision: PermissionAllow, Reason: "explicit low-risk user-scoped write policy"}, nil
	}
	if meta.HITLRequired {
		return PermissionEvaluation{Decision: PermissionAsk, Reason: "approval is mandatory"}, nil
	}
	if meta.HITLAdminSkip && request.Identity != nil && request.Identity.Role == auth.RoleAdmin {
		return PermissionEvaluation{Decision: PermissionAllow, Reason: "policy explicitly allows admin execution"}, nil
	}
	if meta.Destructive || meta.HITLAdminSkip {
		return PermissionEvaluation{Decision: PermissionAsk, Reason: "write operation requires approval"}, nil
	}
	return PermissionEvaluation{Decision: PermissionDeny, Reason: "no matching operation policy"}, nil
}

type ToolACL interface {
	Authorize(context.Context, string) error
}

type RBACToolACL struct{}

func (RBACToolACL) Authorize(ctx context.Context, toolName string) error {
	return auth.ACLInterceptor(ctx, toolName)
}

type AuditRecord struct {
	Time          time.Time `json:"time"`
	UserID        string    `json:"user_id,omitempty"`
	Role          string    `json:"role,omitempty"`
	Tool          string    `json:"tool"`
	Phase         string    `json:"phase"`
	Decision      string    `json:"decision"`
	ErrorCode     string    `json:"error_code,omitempty"`
	ArgumentsHash string    `json:"arguments_hash,omitempty"`
	DurationMS    int64     `json:"duration_ms,omitempty"`
}

type AuditSink interface {
	Record(context.Context, AuditRecord)
}

type NoopAuditSink struct{}

func (NoopAuditSink) Record(context.Context, AuditRecord) {}

type InMemoryAuditSink struct {
	mu      sync.Mutex
	records []AuditRecord
}

func (s *InMemoryAuditSink) Record(_ context.Context, record AuditRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, record)
}

func (s *InMemoryAuditSink) Records() []AuditRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]AuditRecord(nil), s.records...)
}

type ToolExecutorOption func(*ToolExecutor)

func WithPermissionEvaluator(evaluator PermissionEvaluator) ToolExecutorOption {
	return func(executor *ToolExecutor) {
		if evaluator != nil {
			executor.permissions = evaluator
		}
	}
}

func WithToolACL(acl ToolACL) ToolExecutorOption {
	return func(executor *ToolExecutor) {
		if acl != nil {
			executor.acl = acl
		}
	}
}

func WithAuditSink(sink AuditSink) ToolExecutorOption {
	return func(executor *ToolExecutor) {
		if sink != nil {
			executor.audit = sink
		}
	}
}

func WithDefaultToolTimeout(timeout time.Duration) ToolExecutorOption {
	return func(executor *ToolExecutor) {
		if timeout > 0 {
			executor.defaultTimeout = timeout
		}
	}
}

func WithMaxDelegationConcurrency(maximum int) ToolExecutorOption {
	return func(executor *ToolExecutor) {
		if maximum > 0 {
			executor.delegationSlots = make(chan struct{}, maximum)
		}
	}
}

// ToolExecutor owns the only user-facing execution pipeline:
// lookup -> schema -> ACL -> permission -> approval -> timeout/execute ->
// normalization -> audit.
type ToolExecutor struct {
	registry        *ToolRegistry
	acl             ToolACL
	permissions     PermissionEvaluator
	audit           AuditSink
	defaultTimeout  time.Duration
	delegationSlots chan struct{}
}

func NewToolExecutor(registry *ToolRegistry, options ...ToolExecutorOption) *ToolExecutor {
	executor := &ToolExecutor{
		registry:        registry,
		acl:             RBACToolACL{},
		permissions:     DefaultPermissionEvaluator{},
		audit:           NoopAuditSink{},
		defaultTimeout:  defaultToolTimeout,
		delegationSlots: make(chan struct{}, defaultMaxDelegationConcurrency),
	}
	for _, option := range options {
		option(executor)
	}
	return executor
}

func (e *ToolExecutor) Get(name string) (tool.InvokableTool, bool) {
	if e == nil || e.registry == nil {
		return nil, false
	}
	_, _, _, ok := e.registry.getDefinition(name)
	if !ok {
		return nil, false
	}
	return &executingTool{executor: e, name: name}, true
}

func (e *ToolExecutor) GetBaseTools() []tool.BaseTool {
	if e == nil || e.registry == nil {
		return nil
	}
	infos := e.registry.ListTools()
	tools := make([]tool.BaseTool, 0, len(infos))
	for _, info := range infos {
		if wrapped, ok := e.Get(info.Name); ok {
			tools = append(tools, wrapped)
		}
	}
	return tools
}

func (e *ToolExecutor) Execute(ctx context.Context, call ToolExecutionCall, options ...tool.Option) (ToolResult, error) {
	started := time.Now()
	result := newToolResult(call.Name, "lookup")
	if e == nil || e.registry == nil {
		result.Error = &ToolError{Code: "executor_unavailable", Message: "tool executor is not configured"}
		return result, nil
	}

	rawTool, info, meta, ok := e.registry.getDefinition(call.Name)
	if !ok {
		result.Error = &ToolError{Code: "unknown_tool", Message: "tool is not registered"}
		e.record(ctx, call, &result, started, call.Arguments)
		return result, nil
	}

	result.Metadata.Phase = "schema"
	canonicalArgs, err := validateToolArguments(info, call.Arguments)
	if err != nil {
		result.Error = &ToolError{Code: "invalid_arguments", Message: err.Error()}
		e.record(ctx, call, &result, started, call.Arguments)
		return result, nil
	}

	result.Metadata.Phase = "acl"
	if err := e.acl.Authorize(ctx, call.Name); err != nil {
		result.Error = &ToolError{Code: "acl_denied", Message: "caller is not allowed to use this tool"}
		e.record(ctx, call, &result, started, canonicalArgs)
		return result, nil
	}

	identity := auth.GetAuthContext(ctx)
	if identity == nil {
		result.Error = &ToolError{Code: "acl_denied", Message: "authenticated identity is required"}
		e.record(ctx, call, &result, started, canonicalArgs)
		return result, nil
	}
	result.Metadata.Phase = "permission"
	evaluation, err := e.permissions.Evaluate(ctx, PermissionRequest{
		Identity: identity, ToolName: call.Name, Arguments: canonicalArgs, Metadata: meta,
	})
	if err != nil {
		result.Error = &ToolError{Code: "permission_evaluation_failed", Message: "permission evaluation failed"}
		e.record(ctx, call, &result, started, canonicalArgs)
		return result, nil
	}
	switch evaluation.Decision {
	case PermissionAllow:
	case PermissionAsk:
		if isBatchApprovedCall(ctx, identity.UserID, call.Name, canonicalArgs) {
			break
		}
		if isBatchExecutionRequired(ctx) {
			result.Error = &ToolError{
				Code:    "batch_required",
				Message: "请把同一用户请求中已经确定的全部修改操作合并到一次 batch_execute，不要逐项请求审批",
			}
			e.record(ctx, call, &result, started, canonicalArgs)
			return result, nil
		}
		result.Metadata.Phase = "approval"
		approvalErr := hitl.ConsumeApprovalCapability(ctx, hitl.ApprovalUse{
			RunID:    hitl.GetRunID(ctx),
			OwnerID:  identity.UserID,
			ToolName: call.Name,
			ToolArgs: canonicalArgs,
		})
		switch {
		case approvalErr == nil:
		case errors.Is(approvalErr, hitl.ErrNoApprovalCapability):
			runID := hitl.GetRunID(ctx)
			mode := GetApprovalMode(ctx)
			toolCallID := compose.GetToolCallID(ctx)
			logger.Debugf("[executor] interrupt: tool=%s runID=%q mode=%q toolCallID=%q identity=%s/%s", call.Name, runID, mode, toolCallID, identity.UserID, identity.Role)
			if runID == "" {
				result.Error = &ToolError{Code: "approval_context_missing", Message: "approval run context is required"}
				e.record(ctx, call, &result, started, canonicalArgs)
				return result, nil
			}
			request := hitl.PendingApprovalRequest{
				Description:  formatApprovalDesc(call.Name, canonicalArgs),
				Presentation: formatApprovalPresentation(call.Name, canonicalArgs),
				ToolName:     call.Name,
				ToolArgs:     canonicalArgs,
				ToolCallID:   toolCallID,
			}
			if err := hitl.InterruptForToolApproval(ctx, request); err != nil {
				logger.Debugf("[executor] InterruptForToolApproval failed: %v", err)
				return ToolResult{}, err
			}
			return ToolResult{}, errors.New("approval interrupt did not stop execution")
		case hitl.IsTerminalApprovalError(approvalErr):
			result.Error = &ToolError{Code: approvalErrorCode(approvalErr), Message: "tool approval was not valid"}
			e.record(ctx, call, &result, started, canonicalArgs)
			return result, nil
		case errors.Is(approvalErr, hitl.ErrApprovalSuggested):
			feedback := hitl.GetSuggestionFeedback(ctx)
			result.Error = &ToolError{Code: "approval_suggested", Message: feedback}
			e.record(ctx, call, &result, started, canonicalArgs)
			return result, nil
		default:
			result.Error = &ToolError{Code: "approval_failed", Message: "approval validation failed"}
			e.record(ctx, call, &result, started, canonicalArgs)
			return result, nil
		}
	case PermissionDeny:
		result.Error = &ToolError{Code: "permission_denied", Message: evaluation.Reason}
		e.record(ctx, call, &result, started, canonicalArgs)
		return result, nil
	default:
		result.Error = &ToolError{Code: "permission_denied", Message: "permission result was not explicit"}
		e.record(ctx, call, &result, started, canonicalArgs)
		return result, nil
	}

	result.Metadata.Phase = "execute"
	timeout := call.Timeout
	if timeout <= 0 {
		timeout = e.defaultTimeout
	}
	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	if meta.Delegation {
		select {
		case e.delegationSlots <- struct{}{}:
			defer func() { <-e.delegationSlots }()
		case <-execCtx.Done():
			if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
				result.Error = &ToolError{Code: "tool_timeout", Message: "subagent delegation timed out"}
			} else {
				result.Error = &ToolError{Code: "tool_cancelled", Message: "subagent delegation was cancelled"}
			}
			e.record(ctx, call, &result, started, canonicalArgs)
			return result, nil
		}
	}

	type invocationResult struct {
		content string
		err     error
	}
	done := make(chan invocationResult, 1)
	go func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				done <- invocationResult{err: fmt.Errorf("tool panicked: %v", recovered)}
			}
		}()
		content, err := rawTool.InvokableRun(execCtx, canonicalArgs, options...)
		done <- invocationResult{content: content, err: err}
	}()

	select {
	case <-execCtx.Done():
		if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			result.Error = &ToolError{Code: "tool_timeout", Message: "tool execution timed out"}
		} else {
			result.Error = &ToolError{Code: "tool_cancelled", Message: "tool execution was cancelled"}
		}
	case invocation := <-done:
		if invocation.err != nil {
			if _, interrupted := compose.ExtractInterruptInfo(invocation.err); interrupted {
				return ToolResult{}, invocation.err
			}
			if _, interrupted := compose.IsInterruptRerunError(invocation.err); interrupted {
				return ToolResult{}, invocation.err
			}
			result.Error = &ToolError{Code: "tool_execution_failed", Message: invocation.err.Error()}
		} else {
			result.Content = TrimResult(invocation.content, DefaultMaxResultBytes)
			result.Metadata.Phase = "complete"
		}
	}
	e.record(ctx, call, &result, started, canonicalArgs)
	return result, nil
}

func newToolResult(name, phase string) ToolResult {
	return ToolResult{
		Metadata: ToolResultMetadata{
			Tool: name, Phase: phase, Trusted: false,
		},
	}
}

func approvalErrorCode(err error) string {
	switch {
	case errors.Is(err, hitl.ErrApprovalRejected):
		return "approval_rejected"
	case errors.Is(err, hitl.ErrApprovalSuggested):
		return "approval_suggested"
	case errors.Is(err, hitl.ErrApprovalExpired):
		return "approval_expired"
	case errors.Is(err, hitl.ErrApprovalConsumed):
		return "approval_replayed"
	case errors.Is(err, hitl.ErrApprovalMismatch):
		return "approval_mismatch"
	default:
		return "approval_failed"
	}
}

func (e *ToolExecutor) record(
	ctx context.Context,
	call ToolExecutionCall,
	result *ToolResult,
	started time.Time,
	canonicalArgs string,
) {
	elapsed := time.Since(started)
	result.Metadata.DurationMS = elapsed.Milliseconds()
	hash := sha256.Sum256([]byte(canonicalArgs))
	record := AuditRecord{
		Time:          time.Now().UTC(),
		Tool:          call.Name,
		Phase:         result.Metadata.Phase,
		ArgumentsHash: hex.EncodeToString(hash[:]),
		DurationMS:    elapsed.Milliseconds(),
	}
	if identity := auth.GetAuthContext(ctx); identity != nil {
		record.UserID = identity.UserID
		record.Role = identity.Role
	}
	if result.Error == nil {
		record.Decision = "allow"
	} else {
		record.Decision = "deny"
		record.ErrorCode = result.Error.Code
	}
	e.audit.Record(ctx, record)
}

type executingTool struct {
	executor *ToolExecutor
	name     string
}

func (t *executingTool) Info(context.Context) (*schema.ToolInfo, error) {
	if t == nil || t.executor == nil || t.executor.registry == nil {
		return nil, errors.New("tool executor is not configured")
	}
	_, info, _, ok := t.executor.registry.getDefinition(t.name)
	if !ok {
		return nil, fmt.Errorf("tool %q is not registered", t.name)
	}
	return info, nil
}

func (t *executingTool) InvokableRun(ctx context.Context, arguments string, options ...tool.Option) (string, error) {
	result, err := t.executor.Execute(ctx, ToolExecutionCall{Name: t.name, Arguments: arguments}, options...)
	if err != nil {
		return "", err
	}
	return result.ModelContent()
}
