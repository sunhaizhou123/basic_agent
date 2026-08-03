package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"basic_agent/internal/auth"
	"basic_agent/internal/hitl"
	"basic_agent/internal/logger"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
)

const (
	planExecuteToolName = "plan_execute"
	maxPlanSteps        = 32
	maxPlanLevels       = 16
)

// PlanStep represents one step in the execution plan.
type PlanStep struct {
	ID          string         `json:"id"          jsonschema:"description=步骤唯一标识，用于依赖引用，如 step1"`
	ToolName    string         `json:"tool_name"   jsonschema:"description=要执行的工具名称"`
	Arguments   map[string]any `json:"arguments"   jsonschema:"description=该工具的完整参数对象"`
	DependsOn   []string       `json:"depends_on,omitempty" jsonschema:"description=依赖的前置步骤ID列表，空表示可立即执行"`
	Description string         `json:"description,omitempty" jsonschema:"description=步骤简短描述"`
}

// PlanExecuteParams groups all steps for a dependency-aware execution plan.
type PlanExecuteParams struct {
	Steps []PlanStep `json:"steps" jsonschema:"description=按依赖关系组织的执行步骤列表"`
}

// PlanStepResult captures the outcome of one step.
type PlanStepResult struct {
	ID       string `json:"id"`
	ToolName string `json:"tool_name"`
	Status   string `json:"status"` // "completed" | "failed" | "skipped"
	Content  string `json:"content,omitempty"`
	Error    string `json:"error,omitempty"`
}

// PlanExecuteResult is the aggregated result of the entire plan.
type PlanExecuteResult struct {
	Steps     []PlanStepResult `json:"steps"`
	Summary   string           `json:"summary"`
	Total     int              `json:"total"`
	Completed int              `json:"completed"`
	Failed    int              `json:"failed"`
	Skipped   int              `json:"skipped"`
}

// preparedPlanStep holds validated and canonicalized data for one plan step.
type preparedPlanStep struct {
	id            string
	name          string
	canonicalArgs string
	description   string
	dependsOn     []string
}

// canonicalPlanStep is used for building the approval payload.
type canonicalPlanStep struct {
	ID          string          `json:"id"`
	ToolName    string          `json:"tool_name"`
	Arguments   json.RawMessage `json:"arguments"`
	DependsOn   []string        `json:"depends_on,omitempty"`
	Description string          `json:"description,omitempty"`
}

type canonicalPlan struct {
	Steps []canonicalPlanStep `json:"steps"`
}

// PlanProgressCallback is called by plan_execute to report SSE progress events.
type PlanProgressCallback func(event string, data map[string]any)

type planProgressKey struct{}

// WithPlanProgressCallback injects a progress callback into the context.
func WithPlanProgressCallback(ctx context.Context, cb PlanProgressCallback) context.Context {
	if cb == nil {
		return ctx
	}
	return context.WithValue(ctx, planProgressKey{}, cb)
}

// GetPlanProgressCallback retrieves the progress callback from the context.
func GetPlanProgressCallback(ctx context.Context) PlanProgressCallback {
	cb, _ := ctx.Value(planProgressKey{}).(PlanProgressCallback)
	return cb
}

// topologicalSort validates the dependency graph and returns execution levels.
// Level 0 contains steps with no dependencies; level N contains steps whose
// dependencies are all in levels 0..N-1. Returns an error if cycles are detected,
// unknown dependencies exist, or the number of levels exceeds maxPlanLevels.
func topologicalSort(steps []PlanStep) ([][]PlanStep, error) {
	if len(steps) == 0 {
		return nil, errors.New("步骤列表不能为空")
	}
	if len(steps) > maxPlanSteps {
		return nil, fmt.Errorf("步骤数量超过上限 %d", maxPlanSteps)
	}

	// Check duplicate IDs
	idSet := make(map[string]int, len(steps))
	for i, step := range steps {
		id := step.ID
		if id == "" {
			return nil, fmt.Errorf("第 %d 步缺少 id", i+1)
		}
		if _, dup := idSet[id]; dup {
			return nil, fmt.Errorf("步骤 ID %q 重复", id)
		}
		idSet[id] = i
	}

	// Check self-dependencies and unknown dependencies
	for _, step := range steps {
		for _, dep := range step.DependsOn {
			if dep == step.ID {
				return nil, fmt.Errorf("步骤 %q 自依赖", step.ID)
			}
			if _, exists := idSet[dep]; !exists {
				return nil, fmt.Errorf("步骤 %q 依赖不存在的步骤 %q", step.ID, dep)
			}
		}
	}

	// Kahn's algorithm
	inDegree := make(map[string]int, len(steps))
	for _, step := range steps {
		if _, ok := inDegree[step.ID]; !ok {
			inDegree[step.ID] = 0
		}
	}
	dependents := make(map[string][]string) // dep -> list of step IDs that depend on it
	for _, step := range steps {
		for _, dep := range step.DependsOn {
			inDegree[step.ID]++
			dependents[dep] = append(dependents[dep], step.ID)
		}
	}

	stepByID := make(map[string]*PlanStep, len(steps))
	for i := range steps {
		stepByID[steps[i].ID] = &steps[i]
	}

	var levels [][]PlanStep
	processed := 0
	for {
		// Find all nodes with inDegree == 0
		var currentLevel []string
		for id, deg := range inDegree {
			if deg == 0 {
				currentLevel = append(currentLevel, id)
			}
		}
		if len(currentLevel) == 0 {
			break
		}

		// Sort for deterministic ordering
		sort.Strings(currentLevel)

		var levelSteps []PlanStep
		for _, id := range currentLevel {
			levelSteps = append(levelSteps, *stepByID[id])
			delete(inDegree, id)
		}
		levels = append(levels, levelSteps)
		processed += len(currentLevel)

		// Decrease in-degree for dependents
		for _, id := range currentLevel {
			for _, depID := range dependents[id] {
				inDegree[depID]--
			}
		}
	}

	if processed != len(steps) {
		return nil, errors.New("依赖图存在循环，无法排序")
	}

	if len(levels) > maxPlanLevels {
		return nil, fmt.Errorf("依赖层级超过上限 %d，请简化依赖关系", maxPlanLevels)
	}

	return levels, nil
}

// newScopedPlanExecuteTool creates a plan_execute tool scoped to the given
// assigned tools. It follows the same scoping pattern as newScopedBatchExecuteTool.
func newScopedPlanExecuteTool(executor *ToolExecutor, assigned []tool.BaseTool) (tool.BaseTool, bool, error) {
	if executor == nil || executor.registry == nil {
		return nil, false, errors.New("tool executor is required")
	}

	allowed := make(map[string]struct{})
	for _, candidate := range assigned {
		wrapped, ok := candidate.(*executingTool)
		if !ok || wrapped.executor != executor {
			return nil, false, errors.New("plan scope contains a raw or foreign tool")
		}
		meta, exists := executor.registry.GetMeta(wrapped.name)
		if !exists {
			return nil, false, fmt.Errorf("plan scope tool %q is not registered", wrapped.name)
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
	description := "一次执行含依赖关系的多个修改操作，无依赖的操作并行执行，有依赖的按顺序执行。" +
		"只允许以下工具：" + strings.Join(names, "、")

	planTool, err := utils.InferTool[PlanExecuteParams, string](
		planExecuteToolName,
		description,
		func(ctx context.Context, params PlanExecuteParams) (string, error) {
			result, runErr := executor.executePlan(ctx, params, allowed)
			if runErr != nil {
				return "", runErr
			}
			return result.ModelContent()
		},
	)
	if err != nil {
		return nil, false, fmt.Errorf("create scoped plan tool: %w", err)
	}
	return planTool, true, nil
}

func (e *ToolExecutor) executePlan(
	ctx context.Context,
	params PlanExecuteParams,
	allowed map[string]struct{},
) (ToolResult, error) {
	started := time.Now()
	call := ToolExecutionCall{Name: planExecuteToolName}
	result := newToolResult(planExecuteToolName, "schema")

	canonicalArgs, preparedSteps, levels, needsApproval, preflightErr := e.preflightPlan(ctx, params, allowed)
	call.Arguments = canonicalArgs
	if preflightErr != nil {
		result.Error = &ToolError{Code: "invalid_plan", Message: preflightErr.Error()}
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
			ToolName: planExecuteToolName,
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
			presentation := formatPlanApproval(canonicalArgs)
			request := hitl.PendingApprovalRequest{
				Description:  presentation.PlainText(),
				Presentation: presentation,
				ToolName:     planExecuteToolName,
				ToolArgs:     canonicalArgs,
				ToolCallID:   compose.GetToolCallID(ctx),
			}
			if err := hitl.InterruptForToolApproval(ctx, request); err != nil {
				return ToolResult{}, err
			}
			return ToolResult{}, errors.New("approval interrupt did not stop plan execution")
		case hitl.IsTerminalApprovalError(approvalErr):
			result.Error = &ToolError{Code: approvalErrorCode(approvalErr), Message: "plan approval was not valid"}
			e.record(ctx, call, &result, started, canonicalArgs)
			return result, nil
		default:
			result.Error = &ToolError{Code: "approval_failed", Message: "plan approval validation failed"}
			e.record(ctx, call, &result, started, canonicalArgs)
			return result, nil
		}
	}

	// Execute levels
	result.Metadata.Phase = "execute"
	completedSteps := make(map[string]string) // stepID -> result summary
	failedSteps := make(map[string]bool)      // stepID -> true if failed
	allStepResults := make([]PlanStepResult, 0, len(preparedSteps))

	// Build stepID -> preparedStep lookup for execution
	preparedByID := make(map[string]*preparedPlanStep, len(preparedSteps))
	for i := range preparedSteps {
		preparedByID[preparedSteps[i].id] = &preparedSteps[i]
	}

	for levelIdx, level := range levels {
		cb := GetPlanProgressCallback(ctx)
		if cb != nil {
			cb("plan_level_started", map[string]any{
				"level":      levelIdx,
				"step_count": len(level),
			})
		}

		// Determine which steps in this level can actually run
		var runnable []PlanStep
		for _, step := range level {
			allDepsOK := true
			for _, dep := range step.DependsOn {
				if failedSteps[dep] {
					allDepsOK = false
					break
				}
				if _, ok := completedSteps[dep]; !ok {
					allDepsOK = false
					break
				}
			}
			if !allDepsOK {
				allStepResults = append(allStepResults, PlanStepResult{
					ID:       step.ID,
					ToolName: step.ToolName,
					Status:   "skipped",
					Error:    "前置步骤失败或未完成",
				})
				failedSteps[step.ID] = true // propagate skip as failure for downstream
				continue
			}
			runnable = append(runnable, step)
		}

		if len(runnable) == 0 {
			if cb != nil {
				cb("plan_level_completed", map[string]any{
					"level":     levelIdx,
					"completed": 0,
					"failed":    len(level),
				})
			}
			continue
		}

		// Execute runnable steps in parallel
		levelResults := executePlanLevel(ctx, e, runnable, levelIdx, identity.UserID, preparedByID)

		for _, sr := range levelResults {
			allStepResults = append(allStepResults, sr)
			if sr.Status == "completed" {
				summary := sr.Content
				if summary == "" {
					summary = "已完成"
				}
				completedSteps[sr.ID] = summary
			} else {
				failedSteps[sr.ID] = true
			}
		}

		levelCompleted := 0
		levelFailed := 0
		for _, sr := range levelResults {
			if sr.Status == "completed" {
				levelCompleted++
			} else {
				levelFailed++
			}
		}
		if cb != nil {
			cb("plan_level_completed", map[string]any{
				"level":     levelIdx,
				"completed": levelCompleted,
				"failed":    levelFailed,
			})
		}
	}

	// Aggregate final result
	agg := aggregatePlanResults(allStepResults)
	result.Content = fmt.Sprintf("计划执行完成 %d/%d 项（成功 %d，失败 %d，跳过 %d）",
		agg.Completed+agg.Failed+agg.Skipped, agg.Total, agg.Completed, agg.Failed, agg.Skipped)
	aggJSON, _ := json.Marshal(agg)
	if aggJSON != nil {
		result.Content += "\n" + string(aggJSON)
	}
	if result.Error == nil {
		result.Metadata.Phase = "complete"
	}
	e.record(ctx, call, &result, started, canonicalArgs)
	return result, nil
}

func executePlanLevel(
	ctx context.Context,
	executor *ToolExecutor,
	level []PlanStep,
	levelIdx int,
	userID string,
	preparedByID map[string]*preparedPlanStep,
) []PlanStepResult {
	cb := GetPlanProgressCallback(ctx)

	// Announce each step start
	for _, step := range level {
		if cb != nil {
			cb("plan_step_started", map[string]any{
				"step_id":     step.ID,
				"tool_name":   step.ToolName,
				"level":       levelIdx,
				"description": step.Description,
			})
		}
	}

	var mu sync.Mutex
	results := make([]PlanStepResult, len(level))

	var wg sync.WaitGroup
	for i, step := range level {
		wg.Add(1)
		go func(idx int, s PlanStep) {
			defer wg.Done()

			// Look up the prepared (canonicalized) args for this step
			var canonicalArgs string
			if ps, ok := preparedByID[s.ID]; ok {
				canonicalArgs = ps.canonicalArgs
			}

			stepCtx := context.WithValue(ctx, batchApprovedCallKey{}, batchApprovedCall{
				runID:         hitl.GetRunID(ctx),
				ownerID:       userID,
				toolName:      s.ToolName,
				canonicalArgs: canonicalArgs,
			})
			if deadline, ok := ctx.Deadline(); ok {
				remaining := time.Until(deadline)
				if remaining > 0 {
					stepTimeout := remaining / 2 // Use half the remaining time for this step
					if stepTimeout < 30*time.Second {
						stepTimeout = 30 * time.Second
					}
					var cancel context.CancelFunc
					stepCtx, cancel = context.WithTimeout(stepCtx, stepTimeout)
					defer cancel()
				}
			}
			execResult, err := executor.Execute(stepCtx, ToolExecutionCall{
				Name:      s.ToolName,
				Arguments: canonicalArgs,
			})
			sr := PlanStepResult{
				ID:       s.ID,
				ToolName: s.ToolName,
			}
			if err != nil {
				sr.Status = "failed"
				sr.Error = err.Error()
			} else if execResult.Failed() {
				sr.Status = "failed"
				sr.Error = execResult.Error.Message
			} else {
				sr.Status = "completed"
				sr.Content = execResult.Content
			}

			if cb != nil {
				contentPreview := sr.Content
				runes := []rune(contentPreview)
				if len(runes) > 200 {
					contentPreview = string(runes[:200]) + "…"
				}
				cb("plan_step_completed", map[string]any{
					"step_id":         s.ID,
					"tool_name":       s.ToolName,
					"level":           levelIdx,
					"status":          sr.Status,
					"content_preview": contentPreview,
				})
			}

			mu.Lock()
			results[idx] = sr
			mu.Unlock()
		}(i, step)
	}
	wg.Wait()

	return results
}

func (e *ToolExecutor) preflightPlan(
	ctx context.Context,
	params PlanExecuteParams,
	allowed map[string]struct{},
) (string, []preparedPlanStep, [][]PlanStep, bool, error) {
	if e == nil || e.registry == nil {
		return "", nil, nil, false, errors.New("tool executor is not configured")
	}
	if len(params.Steps) == 0 {
		return "", nil, nil, false, errors.New("步骤列表不能为空")
	}
	if len(params.Steps) > maxPlanSteps {
		return "", nil, nil, false, fmt.Errorf("步骤数量超过上限 %d", maxPlanSteps)
	}
	identity := auth.GetAuthContext(ctx)
	if identity == nil {
		return "", nil, nil, false, errors.New("authenticated identity is required")
	}

	// Topological sort
	levels, sortErr := topologicalSort(params.Steps)
	if sortErr != nil {
		return "", nil, nil, false, sortErr
	}

	// Validate and prepare each step
	seen := make(map[string]struct{})
	prepared := make([]preparedPlanStep, 0, len(params.Steps))
	canonical := canonicalPlan{Steps: make([]canonicalPlanStep, 0, len(params.Steps))}
	needsApproval := false

	for _, step := range params.Steps {
		name := step.ToolName
		if name == "" {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 缺少 tool_name", step.ID)
		}
		if name == batchExecuteToolName {
			return "", nil, nil, false, errors.New("计划不能嵌套 batch_execute")
		}
		if name == planExecuteToolName {
			return "", nil, nil, false, errors.New("计划不能嵌套 plan_execute")
		}
		if _, ok := allowed[name]; !ok {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 的工具 %q 不在当前 Agent 的授权范围内", step.ID, name)
		}
		rawTool, info, meta, ok := e.registry.getDefinition(name)
		if !ok || rawTool == nil {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 的工具 %q 未注册", step.ID, name)
		}
		if meta.ReadOnly || meta.Delegation {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 的工具 %q 不是可批量审批的修改操作（plan_execute 只放修改操作，只读查询先单独完成）", step.ID, name)
		}

		rawArgs, err := json.Marshal(step.Arguments)
		if err != nil {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 参数无法编码: %w", step.ID, err)
		}
		canonicalArgs, err := validateToolArguments(info, string(rawArgs))
		if err != nil {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 参数无效: %w", step.ID, err)
		}
		if err := e.validateToolPaths(ctx, name, canonicalArgs); err != nil {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 路径校验失败: %w", step.ID, err)
		}
		duplicateKey := name + "\x00" + canonicalArgs
		if _, duplicate := seen[duplicateKey]; duplicate {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 与前面的操作完全重复", step.ID)
		}
		seen[duplicateKey] = struct{}{}

		if err := e.acl.Authorize(ctx, name); err != nil {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 无权执行工具 %q", step.ID, name)
		}
		evaluation, err := e.permissions.Evaluate(ctx, PermissionRequest{
			Identity: identity, ToolName: name, Arguments: canonicalArgs, Metadata: meta,
		})
		if err != nil {
			return "", nil, nil, false, fmt.Errorf("步骤 %q 权限评估失败", step.ID)
		}
		switch evaluation.Decision {
		case PermissionAllow:
		case PermissionAsk:
			needsApproval = true
		case PermissionDeny:
			return "", nil, nil, false, fmt.Errorf("步骤 %q 不允许执行：%s", step.ID, evaluation.Reason)
		default:
			return "", nil, nil, false, fmt.Errorf("步骤 %q 权限结果无效", step.ID)
		}

		prepared = append(prepared, preparedPlanStep{
			id:            step.ID,
			name:          name,
			canonicalArgs: canonicalArgs,
			description:   step.Description,
			dependsOn:     step.DependsOn,
		})
		canonical.Steps = append(canonical.Steps, canonicalPlanStep{
			ID:          step.ID,
			ToolName:    name,
			Arguments:   json.RawMessage(canonicalArgs),
			DependsOn:   step.DependsOn,
			Description: step.Description,
		})
	}

	encoded, err := json.Marshal(canonical)
	if err != nil {
		return "", nil, nil, false, fmt.Errorf("编码计划失败: %w", err)
	}

	logger.Debugf("[plan_execute] preflight: steps=%d levels=%d needsApproval=%v", len(params.Steps), len(levels), needsApproval)
	return string(encoded), prepared, levels, needsApproval, nil
}

func aggregatePlanResults(steps []PlanStepResult) PlanExecuteResult {
	agg := PlanExecuteResult{
		Steps: steps,
		Total: len(steps),
	}
	for _, step := range steps {
		switch step.Status {
		case "completed":
			agg.Completed++
		case "failed":
			agg.Failed++
		case "skipped":
			agg.Skipped++
		}
	}
	var summaries []string
	for _, step := range steps {
		statusIcon := "✓"
		if step.Status == "failed" {
			statusIcon = "✗"
		} else if step.Status == "skipped" {
			statusIcon = "⏭"
		}
		summary := step.Content
		if summary == "" {
			summary = step.Error
		}
		if summary == "" {
			summary = step.Status
		}
		summaries = append(summaries, fmt.Sprintf("%s %s(%s): %s", statusIcon, step.ID, step.ToolName, shortText(summary, 80)))
	}
	agg.Summary = strings.Join(summaries, "\n")
	return agg
}
