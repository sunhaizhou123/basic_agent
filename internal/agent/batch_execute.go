package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"basic_agent/internal/auth"
	"basic_agent/internal/hitl"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
)

const (
	batchExecuteToolName = "batch_execute"
	maxBatchOperations   = 32
)

// BatchOperation is one exact, pre-declared modifying Tool Call.
type BatchOperation struct {
	ToolName  string         `json:"tool_name" jsonschema:"description=要执行的修改工具名称"`
	Arguments map[string]any `json:"arguments" jsonschema:"description=该工具的完整参数对象"`
}

// BatchExecuteParams groups all known modifications for one user request.
// Read-only discovery must happen before this tool is called.
type BatchExecuteParams struct {
	Operations []BatchOperation `json:"operations" jsonschema:"description=按顺序执行的完整修改操作列表"`
}

type preparedBatchOperation struct {
	name          string
	canonicalArgs string
}

type canonicalBatchOperation struct {
	ToolName  string          `json:"tool_name"`
	Arguments json.RawMessage `json:"arguments"`
}

type canonicalBatch struct {
	Operations []canonicalBatchOperation `json:"operations"`
}

type batchApprovedCall struct {
	runID         string
	ownerID       string
	toolName      string
	canonicalArgs string
}

type batchApprovedCallKey struct{}
type batchExecutionRequiredKey struct{}

func withBatchExecutionRequired(ctx context.Context) context.Context {
	return context.WithValue(ctx, batchExecutionRequiredKey{}, true)
}

func isBatchExecutionRequired(ctx context.Context) bool {
	required, _ := ctx.Value(batchExecutionRequiredKey{}).(bool)
	return required
}

// newScopedBatchExecuteTool returns a coordination tool limited to the exact
// modifying tool subset already assigned to one Agent. It never expands that
// Agent's authority.
func newScopedBatchExecuteTool(executor *ToolExecutor, assigned []tool.BaseTool) (tool.BaseTool, bool, error) {
	if executor == nil || executor.registry == nil {
		return nil, false, errors.New("tool executor is required")
	}

	allowed := make(map[string]struct{})
	for _, candidate := range assigned {
		wrapped, ok := candidate.(*executingTool)
		if !ok || wrapped.executor != executor {
			return nil, false, errors.New("batch scope contains a raw or foreign tool")
		}
		meta, exists := executor.registry.GetMeta(wrapped.name)
		if !exists {
			return nil, false, fmt.Errorf("batch scope tool %q is not registered", wrapped.name)
		}
		if !meta.ReadOnly && !meta.Delegation {
			allowed[wrapped.name] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		return nil, false, nil
	}

	names := make([]string, 0, len(allowed))
	for name := range allowed {
		names = append(names, name)
	}
	sort.Strings(names)
	description := "一次执行同一用户请求中已经确定的全部修改操作，并合并为一次审批。" +
		"只允许以下工具：" + strings.Join(names, "、")

	batchTool, err := utils.InferTool[BatchExecuteParams, string](
		batchExecuteToolName,
		description,
		func(ctx context.Context, params BatchExecuteParams) (string, error) {
			result, runErr := executor.executeBatch(ctx, params, allowed)
			if runErr != nil {
				return "", runErr
			}
			return result.ModelContent()
		},
	)
	if err != nil {
		return nil, false, fmt.Errorf("create scoped batch tool: %w", err)
	}
	return batchTool, true, nil
}

func (e *ToolExecutor) executeBatch(
	ctx context.Context,
	params BatchExecuteParams,
	allowed map[string]struct{},
) (ToolResult, error) {
	started := time.Now()
	call := ToolExecutionCall{Name: batchExecuteToolName}
	result := newToolResult(batchExecuteToolName, "schema")

	canonicalArgs, operations, needsApproval, preflightErr := e.preflightBatch(ctx, params, allowed)
	call.Arguments = canonicalArgs
	if preflightErr != nil {
		result.Error = &ToolError{Code: "invalid_batch", Message: preflightErr.Error()}
		e.record(ctx, call, &result, started, canonicalArgs)
		return result, nil
	}

	identity := auth.GetAuthContext(ctx)
	if identity == nil {
		result.Metadata.Phase = "acl"
		result.Error = &ToolError{Code: "acl_denied", Message: "authenticated identity is required"}
		e.record(ctx, call, &result, started, canonicalArgs)
		return result, nil
	}

	if needsApproval {
		result.Metadata.Phase = "approval"
		approvalErr := hitl.ConsumeApprovalCapability(ctx, hitl.ApprovalUse{
			RunID:    hitl.GetRunID(ctx),
			OwnerID:  identity.UserID,
			ToolName: batchExecuteToolName,
			ToolArgs: canonicalArgs,
		})
		switch {
		case approvalErr == nil:
		case errors.Is(approvalErr, hitl.ErrNoApprovalCapability):
			if hitl.GetRunID(ctx) == "" {
				result.Error = &ToolError{Code: "approval_context_missing", Message: "approval run context is required"}
				e.record(ctx, call, &result, started, canonicalArgs)
				return result, nil
			}
			presentation := formatApprovalPresentation(batchExecuteToolName, canonicalArgs)
			request := hitl.PendingApprovalRequest{
				Description:  presentation.PlainText(),
				Presentation: presentation,
				ToolName:     batchExecuteToolName,
				ToolArgs:     canonicalArgs,
				ToolCallID:   compose.GetToolCallID(ctx),
			}
			if err := hitl.InterruptForToolApproval(ctx, request); err != nil {
				return ToolResult{}, err
			}
			return ToolResult{}, errors.New("approval interrupt did not stop batch execution")
		case hitl.IsTerminalApprovalError(approvalErr):
			result.Error = &ToolError{Code: approvalErrorCode(approvalErr), Message: "batch approval was not valid"}
			e.record(ctx, call, &result, started, canonicalArgs)
			return result, nil
		default:
			result.Error = &ToolError{Code: "approval_failed", Message: "batch approval validation failed"}
			e.record(ctx, call, &result, started, canonicalArgs)
			return result, nil
		}
	}

	result.Metadata.Phase = "execute"
	completed := 0
	var summaries []string
	for index, operation := range operations {
		if ctx.Err() != nil {
			break
		}
		operationCtx := context.WithValue(ctx, batchApprovedCallKey{}, batchApprovedCall{
			runID:         hitl.GetRunID(ctx),
			ownerID:       identity.UserID,
			toolName:      operation.name,
			canonicalArgs: operation.canonicalArgs,
		})
		operationResult, err := e.Execute(operationCtx, ToolExecutionCall{
			Name:      operation.name,
			Arguments: operation.canonicalArgs,
		})
		if err != nil {
			return ToolResult{}, err
		}
		if operationResult.Failed() {
			result.Error = &ToolError{
				Code: "batch_operation_failed",
				Message: fmt.Sprintf("第 %d 项 %s 执行失败：%s",
					index+1, operation.name, operationResult.Error.Message),
			}
			break
		}
		completed++
		summary := strings.TrimSpace(operationResult.Content)
		if summary == "" {
			summary = "已完成"
		}
		summaries = append(summaries, fmt.Sprintf("%d. %s：%s", index+1, operation.name, summary))
	}

	result.Content = fmt.Sprintf("批量操作完成 %d/%d 项", completed, len(operations))
	if len(summaries) > 0 {
		result.Content += "\n" + strings.Join(summaries, "\n")
	}
	if result.Error == nil {
		result.Metadata.Phase = "complete"
	}
	e.record(ctx, call, &result, started, canonicalArgs)
	return result, nil
}

func (e *ToolExecutor) preflightBatch(
	ctx context.Context,
	params BatchExecuteParams,
	allowed map[string]struct{},
) (string, []preparedBatchOperation, bool, error) {
	if e == nil || e.registry == nil {
		return "", nil, false, errors.New("tool executor is not configured")
	}
	if len(params.Operations) == 0 {
		return "", nil, false, errors.New("operations 不能为空")
	}
	if len(params.Operations) > maxBatchOperations {
		return "", nil, false, fmt.Errorf("单次最多允许 %d 项操作", maxBatchOperations)
	}
	identity := auth.GetAuthContext(ctx)
	if identity == nil {
		return "", nil, false, errors.New("authenticated identity is required")
	}

	seen := make(map[string]struct{}, len(params.Operations))
	prepared := make([]preparedBatchOperation, 0, len(params.Operations))
	canonical := canonicalBatch{Operations: make([]canonicalBatchOperation, 0, len(params.Operations))}
	needsApproval := false

	for index, operation := range params.Operations {
		name := strings.TrimSpace(operation.ToolName)
		if name == "" {
			return "", nil, false, fmt.Errorf("第 %d 项缺少 tool_name", index+1)
		}
		if name == batchExecuteToolName {
			return "", nil, false, errors.New("批次不能嵌套 batch_execute")
		}
		if name == planExecuteToolName {
			return "", nil, false, errors.New("批次不能嵌套 plan_execute")
		}
		if _, ok := allowed[name]; !ok {
			return "", nil, false, fmt.Errorf("第 %d 项工具 %q 不在当前 Agent 的授权范围内", index+1, name)
		}
		rawTool, info, meta, ok := e.registry.getDefinition(name)
		if !ok || rawTool == nil {
			return "", nil, false, fmt.Errorf("第 %d 项工具 %q 未注册", index+1, name)
		}
		if meta.ReadOnly || meta.Delegation {
			return "", nil, false, fmt.Errorf("第 %d 项工具 %q 不是可批量审批的修改操作", index+1, name)
		}

		rawArgs, err := json.Marshal(operation.Arguments)
		if err != nil {
			return "", nil, false, fmt.Errorf("第 %d 项参数无法编码: %w", index+1, err)
		}
		canonicalArgs, err := validateToolArguments(info, string(rawArgs))
		if err != nil {
			return "", nil, false, fmt.Errorf("第 %d 项参数无效: %w", index+1, err)
		}
		if err := e.validateToolPaths(ctx, name, canonicalArgs); err != nil {
			return "", nil, false, fmt.Errorf("第 %d 项路径校验失败: %w", index+1, err)
		}
		duplicateKey := name + "\x00" + canonicalArgs
		if _, duplicate := seen[duplicateKey]; duplicate {
			return "", nil, false, fmt.Errorf("第 %d 项与前面的操作完全重复", index+1)
		}
		seen[duplicateKey] = struct{}{}

		if err := e.acl.Authorize(ctx, name); err != nil {
			return "", nil, false, fmt.Errorf("第 %d 项无权执行工具 %q", index+1, name)
		}
		evaluation, err := e.permissions.Evaluate(ctx, PermissionRequest{
			Identity: identity, ToolName: name, Arguments: canonicalArgs, Metadata: meta,
		})
		if err != nil {
			return "", nil, false, fmt.Errorf("第 %d 项权限评估失败", index+1)
		}
		switch evaluation.Decision {
		case PermissionAllow:
		case PermissionAsk:
			needsApproval = true
		case PermissionDeny:
			return "", nil, false, fmt.Errorf("第 %d 项不允许执行：%s", index+1, evaluation.Reason)
		default:
			return "", nil, false, fmt.Errorf("第 %d 项权限结果无效", index+1)
		}

		prepared = append(prepared, preparedBatchOperation{name: name, canonicalArgs: canonicalArgs})
		canonical.Operations = append(canonical.Operations, canonicalBatchOperation{
			ToolName:  name,
			Arguments: json.RawMessage(canonicalArgs),
		})
	}

	encoded, err := json.Marshal(canonical)
	if err != nil {
		return "", nil, false, fmt.Errorf("编码批次失败: %w", err)
	}
	return string(encoded), prepared, needsApproval, nil
}

func isBatchApprovedCall(ctx context.Context, ownerID, toolName, canonicalArgs string) bool {
	approved, ok := ctx.Value(batchApprovedCallKey{}).(batchApprovedCall)
	return ok &&
		approved.runID == hitl.GetRunID(ctx) &&
		approved.ownerID == ownerID &&
		approved.toolName == toolName &&
		approved.canonicalArgs == canonicalArgs
}
