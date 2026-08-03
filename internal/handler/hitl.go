package handler

import (
	"context"
	"errors"
	"net/http"
	"time"

	"basic_agent/internal/agent"
	"basic_agent/internal/auth"
	"basic_agent/internal/hitl"
	"basic_agent/internal/logger"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
	"github.com/gin-gonic/gin"
)

// ResumeSaver 审批完成后保存回复到 checkpoint 的回调
type ResumeSaver interface {
	SaveResumeResult(threadID string, content string, intermediates []*schema.Message)
}

// OwnerScopedResumeSaver is the preferred persistence contract. Implementations
// must verify ownerID when loading and saving a conversation checkpoint.
type OwnerScopedResumeSaver interface {
	SaveResumeResultForOwner(
		ctx context.Context,
		ownerID string,
		threadID string,
		content string,
		intermediates []*schema.Message,
	) error
}

// HITLHandler 人机协同相关 API
type HITLHandler struct {
	approvalStore hitl.ApprovalStore
	runner        *adk.Runner
	einoStore     adk.CheckPointStore
	resumeSaver   ResumeSaver
}

// NewHITLHandler 创建人机协同处理器
func NewHITLHandler(approvalStore hitl.ApprovalStore, runner *adk.Runner, einoStore adk.CheckPointStore, resumeSaver ResumeSaver) *HITLHandler {
	return &HITLHandler{
		approvalStore: approvalStore,
		runner:        runner,
		einoStore:     einoStore,
		resumeSaver:   resumeSaver,
	}
}

// Pending 待审批列表（仅返回当前用户的待审批记录）
func (h *HITLHandler) Pending(c *gin.Context) {
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	// 隔离：只返回当前用户的待审批记录（admin 可查看全部）
	var list []*hitl.InterruptPayload
	if ac.Role == "admin" {
		list = h.approvalStore.ListPending(c.Request.Context())
	} else {
		list = h.approvalStore.ListPendingByUser(c.Request.Context(), ac.UserID)
	}
	if list == nil {
		list = []*hitl.InterruptPayload{}
	}
	// 脱敏：OriginalCaller/DecisionBy 的 SessionID 不得通过 API JSON 泄露
	safe := make([]hitl.InterruptPayload, 0, len(list))
	for _, p := range list {
		safe = append(safe, sanitizePayload(p))
	}
	c.JSON(http.StatusOK, safe)
}

// sanitizePayload 返回一个移除所有 CallerIdentity.SessionID 的 payload 副本，
// 防止 SessionID 通过 API JSON 泄露（违反安全红线）。
func sanitizePayload(p *hitl.InterruptPayload) hitl.InterruptPayload {
	out := *p
	out.OriginalCaller = hitl.CallerIdentity{
		UserID:   p.OriginalCaller.UserID,
		UserName: p.OriginalCaller.UserName,
		Role:     p.OriginalCaller.Role,
	}
	out.DecisionBy = hitl.CallerIdentity{
		UserID:   p.DecisionBy.UserID,
		UserName: p.DecisionBy.UserName,
		Role:     p.DecisionBy.Role,
	}
	return out
}

type approveRequest struct {
	Reason string `json:"reason"`
}

// Approve 批准——更新状态并通过 Runner.ResumeWithParams 恢复 Agent 执行
// 恢复后的输出通过 SSE 流式推送给前端
// 隔离：只有审批发起者（或 admin）才能批准
func (h *HITLHandler) Approve(c *gin.Context) {
	approvalID := c.Param("runId")
	payload, err := h.approvalStore.LoadPayloadIndexed(c.Request.Context(), approvalID)
	if err != nil {
		writeApprovalError(c, err)
		return
	}
	if payload == nil {
		writeApprovalError(c, hitl.ErrApprovalNotFound)
		return
	}

	ac, ok := authenticatedCaller(c)
	if !ok {
		return
	}
	if !canDecide(ac, payload) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权审批其他用户的请求"})
		return
	}

	var req approveRequest
	_ = c.ShouldBindJSON(&req)
	capability, err := h.approvalStore.Approve(c.Request.Context(), hitl.ApprovalDecision{
		ApprovalID:      approvalID,
		ExpectedOwnerID: payload.EffectiveOwnerID(),
		Decider:         callerIdentity(ac),
		Reason:          req.Reason,
	})
	if err != nil {
		writeApprovalError(c, err)
		return
	}

	h.resumeDecision(c, payload, capability, true, req.Reason)
}

type rejectRequest struct {
	Reason string `json:"reason"`
}

type suggestRequest struct {
	Reason string `json:"reason"`
}

// Reject 拒绝——更新状态，恢复执行让 Agent 收到拒绝信息
// 隔离：只有发起者（或 admin）才能拒绝
func (h *HITLHandler) Reject(c *gin.Context) {
	approvalID := c.Param("runId")
	payload, err := h.approvalStore.LoadPayloadIndexed(c.Request.Context(), approvalID)
	if err != nil {
		writeApprovalError(c, err)
		return
	}
	if payload == nil {
		writeApprovalError(c, hitl.ErrApprovalNotFound)
		return
	}

	ac, ok := authenticatedCaller(c)
	if !ok {
		return
	}
	if !canDecide(ac, payload) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权拒绝其他用户的请求"})
		return
	}

	var req rejectRequest
	_ = c.ShouldBindJSON(&req)
	rejected, err := h.approvalStore.Reject(c.Request.Context(), hitl.ApprovalDecision{
		ApprovalID:      approvalID,
		ExpectedOwnerID: payload.EffectiveOwnerID(),
		Decider:         callerIdentity(ac),
		Reason:          req.Reason,
	})
	if err != nil {
		writeApprovalError(c, err)
		return
	}

	h.resumeDecision(c, rejected, nil, false, req.Reason)
}

// Suggest records a soft rejection with user feedback. The agent will see the
// feedback and can re-plan with adjusted parameters.
func (h *HITLHandler) Suggest(c *gin.Context) {
	approvalID := c.Param("runId")
	payload, err := h.approvalStore.LoadPayloadIndexed(c.Request.Context(), approvalID)
	if err != nil {
		writeApprovalError(c, err)
		return
	}
	if payload == nil {
		writeApprovalError(c, hitl.ErrApprovalNotFound)
		return
	}

	ac, ok := authenticatedCaller(c)
	if !ok {
		return
	}
	if !canDecide(ac, payload) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权审批其他用户的请求"})
		return
	}

	var req suggestRequest
	_ = c.ShouldBindJSON(&req)
	if req.Reason == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "建议内容不能为空"})
		return
	}
	suggested, err := h.approvalStore.Suggest(c.Request.Context(), hitl.ApprovalDecision{
		ApprovalID:      approvalID,
		ExpectedOwnerID: payload.EffectiveOwnerID(),
		Decider:         callerIdentity(ac),
		Reason:          req.Reason,
	})
	if err != nil {
		writeApprovalError(c, err)
		return
	}

	h.resumeDecision(c, suggested, nil, false, req.Reason, "approval_suggested")
}

func (h *HITLHandler) resumeDecision(
	c *gin.Context,
	payload *hitl.InterruptPayload,
	capability *hitl.ApprovalCapability,
	approved bool,
	reason string,
	overrideCode ...string,
) {
	code := decisionCode(approved)
	if len(overrideCode) > 0 && overrideCode[0] != "" {
		code = overrideCode[0]
	}

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")
	c.Header("X-Accel-Buffering", "no")
	c.Writer.Flush()

	ctx, err := buildApprovalResumeContext(c.Request.Context(), payload, capability, approved, code, reason)
	if err != nil {
		sseWrite(c, "error", map[string]string{"code": "invalid_original_identity"})
		sseWrite(c, "done", map[string]string{})
		return
	}

	// 注入计划执行进度回调，供 plan_execute 实时推送 SSE 事件
	ctx = agent.WithPlanProgressCallback(ctx, func(event string, data map[string]any) {
		sseWrite(c, event, data)
	})

	if h.runner == nil || h.einoStore == nil {
		if !approved {
			sseWrite(c, "tool_result", map[string]any{
				"tool_name": payload.ToolName,
				"error": map[string]string{
					"code":    code,
					"message": reason,
				},
			})
		}
		sseWrite(c, "done", map[string]string{})
		return
	}

	iter, resumeErr := h.runner.ResumeWithParams(ctx, payload.RunID, &adk.ResumeParams{
		Targets: map[string]any{
			payload.InterruptID: hitl.ApprovalResumeData{
				Approved: approved,
				Reason:   reason,
				Code:     code,
			},
		},
	})
	if resumeErr != nil {
		logger.Warnf("HITL resume failed: %s", resumeErr.Error())
		errorCode, message := FormatResumeFailure(resumeErr.Error())
		sseWrite(c, "error", map[string]string{
			"code":    errorCode,
			"message": message,
		})
		sseWrite(c, "done", map[string]string{})
		return
	}

	fullContent, intermediates := h.streamResumeOutput(c, ctx, payload, iter)

	if (fullContent != "" || len(intermediates) > 0) && h.resumeSaver != nil {
		if scoped, ok := h.resumeSaver.(OwnerScopedResumeSaver); ok {
			if err := scoped.SaveResumeResultForOwner(
				ctx,
				payload.EffectiveOwnerID(),
				payload.ThreadID,
				fullContent,
				intermediates,
			); err != nil {
				logger.Debugf("save owner-scoped resume result failed: %s", err)
			}
		} else {
			// The legacy callback cannot prove checkpoint ownership. Skipping
			// persistence is safer than writing with only a caller-supplied ID.
			logger.Debugf("skip resume persistence: saver is not owner-scoped")
		}
	}

	// 恢复时使用统一 accept_edits 审批策略
	sseWrite(c, "done", map[string]string{})
}

func buildApprovalResumeContext(
	base context.Context,
	payload *hitl.InterruptPayload,
	capability *hitl.ApprovalCapability,
	approved bool,
	code string,
	reason string,
) (context.Context, error) {
	if payload == nil {
		return nil, errors.New("approval payload is required")
	}
	original := payload.OriginalCaller
	if original.UserID == "" ||
		original.Role == "" ||
		original.UserID != payload.EffectiveOwnerID() {
		return nil, errors.New("approval original identity is invalid")
	}
	if approved && (capability == nil ||
		capability.ApprovalID() != payload.EffectiveApprovalID() ||
		capability.RunID() != payload.RunID ||
		capability.OwnerID() != payload.EffectiveOwnerID()) {
		return nil, errors.New("approval capability does not match payload")
	}

	// Resume as the original caller. The approving administrator is audit data
	// only and never becomes the runtime identity.
	ctx := auth.WithAuthContext(base, &auth.AuthContext{
		UserID:    original.UserID,
		UserName:  original.UserName,
		Role:      original.Role,
		SessionID: original.SessionID,
	})
	// 恢复时始终使用 accept_edits 审批策略
	ctx = agent.WithApprovalMode(ctx, agent.ApprovalModeAcceptEdits)
	// 恢复执行必须携带 runID，否则 ConsumeApprovalCapability 因空 RunID
	// 返回 ErrApprovalMismatch（终态错误），导致 "batch approval was not valid"；
	// 同时 SetPendingApproval 也因空 runID 拒绝二次中断和 ask_user_question。
	ctx = hitl.WithRunID(ctx, payload.RunID)
	if approved {
		ctx = hitl.WithApprovalCapability(ctx, capability)
	} else if code == "approval_suggested" {
		ctx = hitl.WithApprovalSuggestion(ctx, payload, reason)
	} else {
		ctx = hitl.WithApprovalRejection(ctx, payload)
	}
	return ctx, nil
}

func authenticatedCaller(c *gin.Context) (*auth.AuthContext, bool) {
	value, exists := c.Get("auth_context")
	if !exists {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "authentication required"})
		return nil, false
	}
	ac, ok := value.(*auth.AuthContext)
	if !ok || ac == nil || ac.UserID == "" || ac.Role == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid authentication context"})
		return nil, false
	}
	return ac, true
}

func callerIdentity(ac *auth.AuthContext) hitl.CallerIdentity {
	return hitl.CallerIdentity{
		UserID:    ac.UserID,
		UserName:  ac.UserName,
		Role:      ac.Role,
		SessionID: ac.SessionID,
	}
}

func canDecide(ac *auth.AuthContext, payload *hitl.InterruptPayload) bool {
	return ac.Role == "admin" || ac.UserID == payload.EffectiveOwnerID()
}

func decisionCode(approved bool) string {
	if approved {
		return "approval_granted"
	}
	return "approval_rejected"
}

func writeApprovalError(c *gin.Context, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, hitl.ErrApprovalNotFound):
		status = http.StatusNotFound
	case errors.Is(err, hitl.ErrApprovalRejected),
		errors.Is(err, hitl.ErrApprovalExpired),
		errors.Is(err, hitl.ErrApprovalConsumed),
		errors.Is(err, hitl.ErrApprovalConflict):
		status = http.StatusConflict
	case errors.Is(err, hitl.ErrApprovalMismatch),
		errors.Is(err, hitl.ErrInvalidApproval):
		status = http.StatusUnprocessableEntity
	}
	c.JSON(status, gin.H{"error": err.Error()})
}

// Status 运行状态
func (h *HITLHandler) Status(c *gin.Context) {
	approvalID := c.Param("runId")
	payload, err := h.approvalStore.LoadPayloadIndexed(c.Request.Context(), approvalID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if payload == nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "运行不存在"})
		return
	}
	// 用户隔离：只有发起者或 admin 才能查看
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	if ac.Role != "admin" && payload.EffectiveOwnerID() != ac.UserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权查看其他用户的运行状态"})
		return
	}
	// 脱敏：OriginalCaller/DecisionBy 的 SessionID 不得通过 API JSON 泄露
	c.JSON(http.StatusOK, sanitizePayload(payload))
}

// streamResumeOutput 从 ResumeWithParams 的迭代器读取输出并通过 SSE 推送
// 返回完整的助手回复内容和工具中间消息，用于保存到 checkpoint
func (h *HITLHandler) streamResumeOutput(
	c *gin.Context,
	resumeCtx context.Context,
	parentApproval *hitl.InterruptPayload,
	iter *adk.AsyncIterator[*adk.TypedAgentEvent[*schema.Message]],
) (string, []*schema.Message) {
	var fullContent string
	var intermediateMsgs []*schema.Message // 收集恢复过程中的 tool_call/tool_result
	tracker := newAgentTracker()

	for {
		event, ok := iter.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			logger.Warnf("HITL 恢复执行错误: %s", event.Err.Error())

			// 通知所有活跃 Agent 错误结束
			for name := range tracker.active {
				sseWrite(c, "agent_status", map[string]any{
					"agent_name": name,
					"status":     "error",
				})
			}

			errorCode, message := FormatResumeFailure(event.Err.Error())
			fullContent = message
			sseWrite(c, "error", map[string]string{
				"code":    errorCode,
				"message": message,
			})
			break
		}

		if event.Output != nil && event.Output.MessageOutput != nil {
			mo := event.Output.MessageOutput
			agentName := event.AgentName

			// --- Agent 状态追踪 ---
			if agentName != "" && agentName != "supervisor" && !tracker.active[agentName] {
				tracker.active[agentName] = true
				displayName := agentDisplayName(agentName)
				sseWrite(c, "agent_status", map[string]any{
					"agent_name":  agentName,
					"status":      "running",
					"description": displayName,
				})
			}

			// --- 工具调用事件 ---
			if mo.Role == schema.Assistant && mo.Message != nil && len(mo.Message.ToolCalls) > 0 {
				for _, tc := range mo.Message.ToolCalls {
					argsPreview := tc.Function.Arguments
					if len(argsPreview) > 200 {
						argsPreview = argsPreview[:200] + "..."
					}
					sseWrite(c, "tool_call", map[string]any{
						"agent_name": agentName,
						"tool_name":  tc.Function.Name,
						"tool_args":  argsPreview,
					})
				}
				intermediateMsgs = append(intermediateMsgs, mo.Message)
			}

			// --- 工具结果事件 ---
			if mo.Role == schema.Tool && mo.ToolName != "" {
				resultPreview := ""
				failureCode := ""
				failureMessage := ""
				toolFailed := false
				if mo.Message != nil && mo.Message.Content != "" {
					resultPreview = mo.Message.Content
					failureCode, failureMessage, toolFailed = userFacingToolFailure(mo.Message.Content)
					if toolFailed {
						resultPreview = failureMessage
					} else if len(resultPreview) > 200 {
						resultPreview = resultPreview[:200] + "..."
					}
				}
				toolResultEvent := map[string]any{
					"agent_name":     agentName,
					"tool_name":      mo.ToolName,
					"result_preview": resultPreview,
					"failed":         toolFailed,
				}
				if toolFailed {
					toolResultEvent["error_code"] = failureCode
					toolResultEvent["message"] = failureMessage
				}
				sseWrite(c, "tool_result", toolResultEvent)

				// 检测 Agent 结束
				if tracker.active[mo.ToolName] {
					delete(tracker.active, mo.ToolName)
					status := "done"
					if toolFailed {
						status = "error"
					}
					agentStatusEvent := map[string]any{
						"agent_name": mo.ToolName,
						"status":     status,
					}
					if toolFailed {
						agentStatusEvent["message"] = failureMessage
					}
					sseWrite(c, "agent_status", agentStatusEvent)
				}

				if mo.Message != nil {
					intermediateMsgs = append(intermediateMsgs, mo.Message)
				}
				if toolFailed && isTerminalToolFailureCode(failureCode) {
					for name := range tracker.active {
						sseWrite(c, "agent_status", map[string]any{
							"agent_name": name,
							"status":     "error",
							"message":    failureMessage,
						})
					}
					tracker.active = make(map[string]bool)
					fullContent = failureMessage
					sseWrite(c, "error", map[string]string{
						"code":    failureCode,
						"message": failureMessage,
					})
					return fullContent, intermediateMsgs
				}
			}

			// --- 内容流式输出（仅 supervisor 最终回复）---
			isSupervisorFinal := agentName == "supervisor" || agentName == ""
			if isSupervisorFinal && mo.Role == schema.Assistant && (mo.Message == nil || len(mo.Message.ToolCalls) == 0) {
				if mo.IsStreaming && mo.MessageStream != nil {
					for {
						chunk, err := mo.MessageStream.Recv()
						if err != nil {
							break
						}
						if chunk != nil && chunk.Content != "" {
							fullContent += chunk.Content
							sseWrite(c, "token", map[string]string{"content": chunk.Content})
						}
					}
				} else if mo.Message != nil && mo.Message.Content != "" {
					content := mo.Message.Content
					fullContent += content
					runes := []rune(content)
					chunkSize := 2
					for i := 0; i < len(runes); i += chunkSize {
						end := i + chunkSize
						if end > len(runes) {
							end = len(runes)
						}
						sseWrite(c, "token", map[string]string{"content": string(runes[i:end])})
						time.Sleep(30 * time.Millisecond)
					}
				}
			}
		}

		// 处理恢复后的再次中断（如多个 HITL 工具连续调用）
		if event.Action != nil && event.Action.Interrupted != nil {
			runIDFromCtx := hitl.GetRunID(resumeCtx)
			identity := auth.GetAuthContext(resumeCtx)
			if identity == nil || parentApproval == nil || runIDFromCtx == "" {
				sseWrite(c, "error", map[string]string{
					"code":    "invalid_approval_context",
					"message": "resume identity, thread or run is missing",
				})
				continue
			}
			persisted := false
			for _, interruptCtx := range event.Action.Interrupted.InterruptContexts {
				if interruptCtx == nil || !interruptCtx.IsRootCause {
					continue
				}
				request, ok := hitl.ApprovalRequestFromInterruptInfo(interruptCtx.Info)
				if !ok {
					continue
				}
				_, _ = hitl.TakePendingApprovalForToolCall(runIDFromCtx, request.ToolCallID)
				next := &hitl.InterruptPayload{
					ApprovalID: request.ApprovalID,
					RunID:      runIDFromCtx,
					OwnerID:    identity.UserID,
					UserID:     identity.UserID,
					OriginalCaller: hitl.CallerIdentity{
						UserID:    identity.UserID,
						UserName:  identity.UserName,
						Role:      identity.Role,
						SessionID: identity.SessionID,
					},
					ThreadID:     parentApproval.ThreadID,
					InterruptID:  interruptCtx.ID,
					ToolCallID:   request.ToolCallID,
					Question:     request.Description,
					Presentation: request.Presentation,
					ToolName:     request.ToolName,
					ToolArgs:     request.ToolArgs,
					Status:       hitl.ApprovalStatusPending,
				}
				if err := h.approvalStore.SavePayloadIndexed(resumeCtx, next); err != nil {
					logger.Debugf("save subsequent approval failed: %s", err)
					sseWrite(c, "error", map[string]string{
						"code":    "approval_persistence_failed",
						"message": "subsequent approval could not be persisted",
					})
					continue
				}
				persisted = true
				sseWrite(c, "interrupted", map[string]any{
					"run_id":            request.ApprovalID,
					"approval_id":       request.ApprovalID,
					"checkpoint_run_id": runIDFromCtx,
					"description":       request.Description,
					"presentation":      request.Presentation,
					"tool_name":         request.ToolName,
				})
			}
			if !persisted {
				sseWrite(c, "error", map[string]string{
					"code":    "invalid_approval_context",
					"message": "interrupted tool call was not bound to an approval request",
				})
			}
		}
	}
	return fullContent, intermediateMsgs
}
