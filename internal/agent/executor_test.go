package agent

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"basic_agent/internal/auth"
	"basic_agent/internal/hitl"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"
)

type executorTestTool struct {
	info  *schema.ToolInfo
	run   func(context.Context, string) (string, error)
	calls atomic.Int32
}

func (t *executorTestTool) Info(context.Context) (*schema.ToolInfo, error) {
	return t.info, nil
}

func (t *executorTestTool) InvokableRun(
	ctx context.Context,
	arguments string,
	_ ...tool.Option,
) (string, error) {
	t.calls.Add(1)
	if t.run == nil {
		return "ok", nil
	}
	return t.run(ctx, arguments)
}

func newExecutorTestTool(name string) *executorTestTool {
	return &executorTestTool{
		info: &schema.ToolInfo{
			Name: name,
			Desc: "executor test tool",
			ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
				"value": {
					Type:     schema.String,
					Required: true,
				},
			}),
		},
	}
}

func adminContext() context.Context {
	return auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "1", UserName: "admin", Role: auth.RoleAdmin, SessionID: "session-1",
	})
}

type fixedPermissionEvaluator struct {
	evaluation PermissionEvaluation
	err        error
}

func (e fixedPermissionEvaluator) Evaluate(context.Context, PermissionRequest) (PermissionEvaluation, error) {
	return e.evaluation, e.err
}

func TestToolExecutor_UnknownToolDenied(t *testing.T) {
	executor := NewToolExecutor(NewToolRegistry())
	result, err := executor.Execute(adminContext(), ToolExecutionCall{
		Name: "missing", Arguments: `{}`,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result.Error == nil || result.Error.Code != "unknown_tool" {
		t.Fatalf("expected unknown_tool, got %#v", result)
	}
}

func TestToolExecutor_LimitsDelegationConcurrency(t *testing.T) {
	raw := newExecutorTestTool("delegated_agent")
	var active atomic.Int32
	var peak atomic.Int32
	raw.run = func(ctx context.Context, _ string) (string, error) {
		current := active.Add(1)
		defer active.Add(-1)
		for {
			previous := peak.Load()
			if current <= previous || peak.CompareAndSwap(previous, current) {
				break
			}
		}
		select {
		case <-time.After(20 * time.Millisecond):
			return "done", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}

	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(raw, ToolMeta{ReadOnly: true, Delegation: true}); err != nil {
		t.Fatal(err)
	}
	executor := NewToolExecutor(registry, WithDefaultToolTimeout(time.Second))

	var wait sync.WaitGroup
	errorsCh := make(chan error, 12)
	for index := 0; index < 12; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			result, err := executor.Execute(adminContext(), ToolExecutionCall{
				Name: "delegated_agent", Arguments: `{"value":"task"}`,
			})
			if err != nil {
				errorsCh <- err
				return
			}
			if result.Error != nil {
				errorsCh <- errors.New(result.Error.Code)
			}
		}()
	}
	wait.Wait()
	close(errorsCh)
	for err := range errorsCh {
		t.Errorf("delegation failed: %v", err)
	}
	if got := peak.Load(); got > defaultMaxDelegationConcurrency {
		t.Fatalf("peak delegation concurrency = %d, limit=%d", got, defaultMaxDelegationConcurrency)
	}
}

func TestToolExecutor_PropagatesNestedInterrupt(t *testing.T) {
	raw := newExecutorTestTool("delegated_agent")
	raw.run = func(context.Context, string) (string, error) {
		return "", compose.NewInterruptAndRerunErr("approval required")
	}
	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(raw, ToolMeta{ReadOnly: true, Delegation: true}); err != nil {
		t.Fatal(err)
	}
	executor := NewToolExecutor(registry)
	result, err := executor.Execute(adminContext(), ToolExecutionCall{
		Name: "delegated_agent", Arguments: `{"value":"task"}`,
	})
	if err == nil {
		t.Fatalf("nested interrupt was normalized instead of propagated: %#v", result)
	}
	if _, ok := compose.IsInterruptRerunError(err); !ok {
		t.Fatalf("unexpected nested interrupt error: %v", err)
	}
}

type schemaParams struct {
	Value string `json:"value" jsonschema:"required"`
}

func TestToolExecutor_ValidatesSchemaBeforeRawTool(t *testing.T) {
	var calls atomic.Int32
	inferred, err := utils.InferTool[schemaParams, string](
		"calculator",
		"schema validation test",
		func(context.Context, schemaParams) (string, error) {
			calls.Add(1)
			return "ok", nil
		},
	)
	if err != nil {
		t.Fatalf("infer tool: %v", err)
	}
	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(inferred, ToolMeta{ReadOnly: true}); err != nil {
		t.Fatalf("register: %v", err)
	}

	result, err := NewToolExecutor(registry).Execute(adminContext(), ToolExecutionCall{
		Name: "calculator", Arguments: `{}`,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if result.Error == nil || result.Error.Code != "invalid_arguments" {
		t.Fatalf("expected invalid_arguments, got %#v", result)
	}
	if calls.Load() != 0 {
		t.Fatalf("raw tool executed %d times after schema rejection", calls.Load())
	}
}

func TestToolExecutor_ACLAllowAndDeny(t *testing.T) {
	allowed := newExecutorTestTool("calculator")
	denied := newExecutorTestTool("delete_user")
	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(allowed, ToolMeta{ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	if err := registry.RegisterWithMeta(denied, ToolMeta{HITLRequired: true}); err != nil {
		t.Fatal(err)
	}
	executor := NewToolExecutor(registry)
	visitor := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "2", Role: auth.RoleVisitor,
	})

	allowResult, err := executor.Execute(visitor, ToolExecutionCall{
		Name: "calculator", Arguments: `{"value":"x"}`,
	})
	if err != nil || allowResult.Error != nil || allowResult.Content != "ok" {
		t.Fatalf("ACL allow failed: result=%#v err=%v", allowResult, err)
	}

	denyResult, err := executor.Execute(visitor, ToolExecutionCall{
		Name: "delete_user", Arguments: `{"value":"x"}`,
	})
	if err != nil {
		t.Fatalf("ACL deny returned runtime error: %v", err)
	}
	if denyResult.Error == nil || denyResult.Error.Code != "acl_denied" {
		t.Fatalf("expected acl_denied, got %#v", denyResult)
	}
	if denied.calls.Load() != 0 {
		t.Fatal("ACL-denied raw tool executed")
	}
}

func TestToolExecutor_ExplicitSafeWriteDoesNotPretendToBeReadOnly(t *testing.T) {
	raw := newExecutorTestTool("save_memory")
	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(raw, ToolMeta{SafeWrite: true}); err != nil {
		t.Fatalf("register safe write: %v", err)
	}
	meta, ok := registry.GetMeta("save_memory")
	if !ok || !meta.SafeWrite || meta.ReadOnly {
		t.Fatalf("safe-write metadata was not preserved: %#v", meta)
	}

	visitor := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "2", Role: auth.RoleVisitor,
	})
	result, err := NewToolExecutor(registry).Execute(visitor, ToolExecutionCall{
		Name: "save_memory", Arguments: `{"value":"x"}`,
	})
	if err != nil || result.Error != nil || result.Content != "ok" {
		t.Fatalf("explicit safe write should execute: result=%#v err=%v", result, err)
	}
	if raw.calls.Load() != 1 {
		t.Fatalf("safe-write raw tool calls = %d, want 1", raw.calls.Load())
	}
}

func TestToolRegistry_RejectsConflictingSafeWritePolicy(t *testing.T) {
	err := NewToolRegistry().RegisterWithMeta(
		newExecutorTestTool("save_memory"),
		ToolMeta{SafeWrite: true, ReadOnly: true},
	)
	if !errors.Is(err, ErrInvalidToolMetadata) {
		t.Fatalf("conflicting safe-write policy error = %v, want %v", err, ErrInvalidToolMetadata)
	}
}

func TestToolExecutor_PermissionAllowAskAndDeny(t *testing.T) {
	testCases := []struct {
		name             string
		decision         PermissionDecision
		wantCode         string
		wantCalls        int32
		wantRuntimeError bool
	}{
		{name: "allow", decision: PermissionAllow, wantCalls: 1},
		{name: "ask", decision: PermissionAsk, wantRuntimeError: true},
		{name: "deny", decision: PermissionDeny, wantCode: "permission_denied"},
		{name: "ambiguous", decision: "", wantCode: "permission_denied"},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			raw := newExecutorTestTool("calculator")
			registry := NewToolRegistry()
			if err := registry.RegisterWithMeta(raw, ToolMeta{ReadOnly: true}); err != nil {
				t.Fatal(err)
			}
			executor := NewToolExecutor(registry, WithPermissionEvaluator(fixedPermissionEvaluator{
				evaluation: PermissionEvaluation{Decision: testCase.decision, Reason: "test policy"},
			}))
			ctx := hitl.WithRunID(adminContext(), "permission-run")
			result, err := executor.Execute(ctx, ToolExecutionCall{
				Name: "calculator", Arguments: `{"value":"x"}`,
			})
			if testCase.wantRuntimeError {
				if err == nil {
					t.Fatalf("ask without capability should interrupt")
				}
			} else {
				if err != nil {
					t.Fatalf("execute: %v", err)
				}
				if testCase.wantCode == "" {
					if result.Error != nil {
						t.Fatalf("unexpected result error: %#v", result)
					}
				} else if result.Error == nil || result.Error.Code != testCase.wantCode {
					t.Fatalf("expected %s, got %#v", testCase.wantCode, result)
				}
			}
			if raw.calls.Load() != testCase.wantCalls {
				t.Fatalf("raw calls=%d, want %d", raw.calls.Load(), testCase.wantCalls)
			}
		})
	}
}

func TestToolExecutor_ApprovalCapabilityIsBoundAndSingleUse(t *testing.T) {
	raw := newExecutorTestTool("delete_user")
	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(raw, ToolMeta{HITLRequired: true}); err != nil {
		t.Fatal(err)
	}
	executor := NewToolExecutor(registry)
	approvalStore := hitl.NewApprovalStore(hitl.NewInMemoryCheckpointStore())
	payload := validExecutorApproval("approval-run", `{"value":"x"}`)
	if err := approvalStore.SavePayload(context.Background(), payload); err != nil {
		t.Fatalf("save approval: %v", err)
	}
	capability, err := approvalStore.Approve(context.Background(), hitl.ApprovalDecision{
		RunID:           payload.RunID,
		ExpectedOwnerID: payload.OwnerID,
		Decider: hitl.CallerIdentity{
			UserID: "approver", Role: auth.RoleAdmin,
		},
	})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	ctx := hitl.WithApprovalCapability(
		hitl.WithRunID(adminContext(), payload.RunID),
		capability,
	)

	result, err := executor.Execute(ctx, ToolExecutionCall{
		Name: "delete_user", Arguments: `{ "value": "x" }`,
	})
	if err != nil || result.Error != nil || raw.calls.Load() != 1 {
		t.Fatalf("approved execution failed: result=%#v err=%v calls=%d", result, err, raw.calls.Load())
	}

	replayed, err := executor.Execute(ctx, ToolExecutionCall{
		Name: "delete_user", Arguments: `{"value":"x"}`,
	})
	if err != nil {
		t.Fatalf("replay should be normalized: %v", err)
	}
	if replayed.Error == nil || replayed.Error.Code != "approval_replayed" {
		t.Fatalf("expected approval_replayed, got %#v", replayed)
	}
	if raw.calls.Load() != 1 {
		t.Fatalf("replayed capability executed raw tool: calls=%d", raw.calls.Load())
	}
}

func TestToolExecutor_RejectedApprovalNeverExecutesRawTool(t *testing.T) {
	raw := newExecutorTestTool("delete_user")
	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(raw, ToolMeta{HITLRequired: true}); err != nil {
		t.Fatal(err)
	}
	approvalStore := hitl.NewApprovalStore(hitl.NewInMemoryCheckpointStore())
	payload := validExecutorApproval("rejection-run", `{"value":"x"}`)
	if err := approvalStore.SavePayload(context.Background(), payload); err != nil {
		t.Fatalf("save approval: %v", err)
	}
	rejected, err := approvalStore.Reject(context.Background(), hitl.ApprovalDecision{
		RunID:           payload.RunID,
		ExpectedOwnerID: payload.OwnerID,
		Decider: hitl.CallerIdentity{
			UserID: "approver", Role: auth.RoleAdmin,
		},
		Reason: "unsafe",
	})
	if err != nil {
		t.Fatalf("reject: %v", err)
	}
	ctx := hitl.WithApprovalRejection(
		hitl.WithRunID(adminContext(), payload.RunID),
		rejected,
	)
	result, err := NewToolExecutor(registry).Execute(ctx, ToolExecutionCall{
		Name: "delete_user", Arguments: `{"value":"x"}`,
	})
	if err != nil {
		t.Fatalf("rejection should be normalized: %v", err)
	}
	if result.Error == nil || result.Error.Code != "approval_rejected" {
		t.Fatalf("expected approval_rejected, got %#v", result)
	}
	if raw.calls.Load() != 0 {
		t.Fatalf("rejected tool executed %d times", raw.calls.Load())
	}
}

func TestToolExecutor_NormalizesToolErrorTimeoutAndCancellation(t *testing.T) {
	t.Run("tool error", func(t *testing.T) {
		raw := newExecutorTestTool("calculator")
		raw.run = func(context.Context, string) (string, error) {
			return "", errors.New("boom")
		}
		result := executeTestTool(t, raw, adminContext(), 0)
		if result.Error == nil || result.Error.Code != "tool_execution_failed" {
			t.Fatalf("expected tool_execution_failed, got %#v", result)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		raw := newExecutorTestTool("calculator")
		raw.run = func(context.Context, string) (string, error) {
			<-release
			return "late", nil
		}
		result := executeTestTool(t, raw, adminContext(), 10*time.Millisecond)
		if result.Error == nil || result.Error.Code != "tool_timeout" {
			t.Fatalf("expected tool_timeout, got %#v", result)
		}
	})

	t.Run("cancellation", func(t *testing.T) {
		release := make(chan struct{})
		defer close(release)
		raw := newExecutorTestTool("calculator")
		raw.run = func(context.Context, string) (string, error) {
			<-release
			return "late", nil
		}
		ctx, cancel := context.WithCancel(adminContext())
		cancel()
		result := executeTestTool(t, raw, ctx, time.Second)
		if result.Error == nil || result.Error.Code != "tool_cancelled" {
			t.Fatalf("expected tool_cancelled, got %#v", result)
		}
	})
}

func TestToolExecutor_AuditsWithoutRawArguments(t *testing.T) {
	raw := newExecutorTestTool("calculator")
	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(raw, ToolMeta{ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	audit := &InMemoryAuditSink{}
	result, err := NewToolExecutor(registry, WithAuditSink(audit)).Execute(
		adminContext(),
		ToolExecutionCall{Name: "calculator", Arguments: `{"value":"secret-value"}`},
	)
	if err != nil || result.Error != nil {
		t.Fatalf("execute: result=%#v err=%v", result, err)
	}
	records := audit.Records()
	if len(records) != 1 {
		t.Fatalf("audit records=%d, want 1", len(records))
	}
	record := records[0]
	if record.Phase != "complete" || record.Decision != "allow" || record.ArgumentsHash == "" {
		t.Fatalf("unexpected audit record: %#v", record)
	}
	if strings.Contains(record.ArgumentsHash, "secret-value") {
		t.Fatal("audit hash leaked raw arguments")
	}
	if result.Metadata.Trusted {
		t.Fatal("model-visible tool output must be marked untrusted")
	}
}

func executeTestTool(
	t *testing.T,
	raw *executorTestTool,
	ctx context.Context,
	timeout time.Duration,
) ToolResult {
	t.Helper()
	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(raw, ToolMeta{ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	result, err := NewToolExecutor(registry).Execute(ctx, ToolExecutionCall{
		Name: "calculator", Arguments: `{"value":"x"}`, Timeout: timeout,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	return result
}

func validExecutorApproval(runID, arguments string) *hitl.InterruptPayload {
	now := time.Now()
	return &hitl.InterruptPayload{
		RunID:       runID,
		OwnerID:     "1",
		UserID:      "1",
		ThreadID:    "1_thread",
		InterruptID: "interrupt-1",
		ToolName:    "delete_user",
		ToolArgs:    arguments,
		Status:      hitl.ApprovalStatusPending,
		OriginalCaller: hitl.CallerIdentity{
			UserID: "1", UserName: "admin", Role: auth.RoleAdmin, SessionID: "session-1",
		},
		CreatedAt: now.Unix(),
		ExpiresAt: now.Add(time.Minute).Unix(),
	}
}
