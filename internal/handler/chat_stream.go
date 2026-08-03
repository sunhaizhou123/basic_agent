package handler

import (
	"time"

	"basic_agent/internal/auth"
	"basic_agent/internal/hitl"
	"basic_agent/internal/logger"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
	"github.com/gin-gonic/gin"
)

// streamAgentRun processes the SSE event iteration loop from the agent runner.
// It handles model output streaming, agent status tracking, tool calls/results,
// and interrupt handling. Returns the accumulated content, intermediate messages,
// API token usage, and whether an interrupt was encountered.
func (h *ChatHandler) streamAgentRun(
	c *gin.Context,
	iter *adk.AsyncIterator[*adk.TypedAgentEvent[*schema.Message]],
	runID string,
	ac *auth.AuthContext,
	threadID string,
) (fullContent string, intermediateMsgs []*schema.Message, apiUsage *schema.TokenUsage, wasInterrupted bool) {
	tracker := newAgentTracker()

	for {
		event, ok := iter.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			// 用户主动停止/断开连接属于正常行为，不视为错误，静默退出
			if c.Request.Context().Err() != nil {
				break
			}
			// 将原始技术错误转换为用户友好的提示，不直接在前端输出 error
			logger.Warnf("Agent 执行错误: %s", event.Err.Error())

			// 通知所有活跃 Agent 错误结束
			for name := range tracker.active {
				sseWrite(c, "agent_status", map[string]any{
					"agent_name": name,
					"status":     "error",
				})
			}
			tracker.active = make(map[string]bool)

			errMsg := FormatAgentError(event.Err.Error())
			fullContent = errMsg
			runes := []rune(errMsg)
			for i := 0; i < len(runes); i += 2 {
				end := i + 2
				if end > len(runes) {
					end = len(runes)
				}
				sseWrite(c, "token", map[string]string{"content": string(runes[i:end])})
				time.Sleep(30 * time.Millisecond)
			}
			break
		}

		// 处理模型输出——区分流式/非流式
		if event.Output != nil && event.Output.MessageOutput != nil {
			mo := event.Output.MessageOutput
			agentName := event.AgentName

			// --- Agent 状态追踪 ---
			// 检测 Agent 启动：首次出现非 supervisor 的 AgentName
			if agentName != "" && agentName != "supervisor" && !tracker.active[agentName] {
				tracker.active[agentName] = true
				displayName := agentDisplayName(agentName)
				sseWrite(c, "agent_status", map[string]any{
					"agent_name":  agentName,
					"status":      "running",
					"description": displayName,
				})
			}

			// --- 模型输出：工具调用 / 内容流式输出 ---
			// 流式模式下（EnableStreaming=true）assistant 的 tool_call 与内容都通过
			// MessageStream 下发，mo.Message 为 nil。必须聚合流并识别 tool_calls，
			// 把 assistant tool_call 消息写入中间历史，否则其工具结果会在 checkpoint
			// 中孤立成无前置 tool_call 的 role=tool 消息，导致后续请求触发模型 400
			// （"Messages with role 'tool' must be a response to a preceding message
			// with 'tool_calls'"）。
			isSupervisorFinal := agentName == "supervisor" || agentName == ""
			if mo.Role == schema.Assistant && mo.IsStreaming && mo.MessageStream != nil {
				var chunks []*schema.Message
				hasToolCalls := false
				for {
					chunk, err := mo.MessageStream.Recv()
					if err != nil {
						break
					}
					if chunk == nil {
						continue
					}
					if len(chunk.ToolCalls) > 0 {
						hasToolCalls = true
					}
					chunks = append(chunks, chunk)
					// 仅 supervisor 最终回复转发内容；工具调用消息内容（通常为空）
					// 不作为 token 混入前端
					if isSupervisorFinal && chunk.Content != "" {
						fullContent += chunk.Content
						sseWrite(c, "token", map[string]string{"content": chunk.Content})
					}
					// 从流式 chunk 中提取 API 返回的真实 token 用量
					if chunk.ResponseMeta != nil && chunk.ResponseMeta.Usage != nil {
						apiUsage = chunk.ResponseMeta.Usage
					}
				}
				if hasToolCalls {
					var msg *schema.Message
					switch len(chunks) {
					case 0:
						msg = nil
					case 1:
						msg = chunks[0]
					default:
						// ConcatMessages 保留 Content、ReasoningContent 与 ToolCalls
						msg, _ = schema.ConcatMessages(chunks)
					}
					if msg != nil {
						for _, tc := range msg.ToolCalls {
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
						// 调用前的内容已实时转发给前端并计入 fullContent，最终由
						// finalizeSend 作为单独 assistant 消息保存；这里只保留
						// tool_calls 与 reasoning_content，避免 checkpoint 中重复。
						savedMsg := *msg
						savedMsg.Content = ""
						intermediateMsgs = append(intermediateMsgs, &savedMsg)
					}
				}
			} else if mo.Role == schema.Assistant && mo.Message != nil && len(mo.Message.ToolCalls) > 0 {
				// 非流式工具调用（兜底）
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
			} else if mo.Role == schema.Assistant && mo.Message != nil && mo.Message.Content != "" {
				// 非流式内容（兜底）
				if isSupervisorFinal {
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
				if mo.Message.ResponseMeta != nil && mo.Message.ResponseMeta.Usage != nil {
					apiUsage = mo.Message.ResponseMeta.Usage
				}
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

				// 检测 Agent 结束：ToolName 等于某活跃 Agent 名（AgentTool 的返回结果）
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
					return fullContent, intermediateMsgs, apiUsage, false
				}
			}

		}

		// 处理中断事件
		if event.Action != nil && event.Action.Interrupted != nil {
			persisted := h.handleInterruptInStream(c, event, runID, ac, threadID)
			if persisted {
				wasInterrupted = true
			}
		}
	}

	return fullContent, intermediateMsgs, apiUsage, wasInterrupted
}

// handleInterruptInStream processes an interrupt event during SSE streaming.
// It looks up the root interrupt context, builds an approval request, persists
// it, and sends the interrupted SSE event. Returns whether the interrupt was
// successfully handled and persisted.
func (h *ChatHandler) handleInterruptInStream(
	c *gin.Context,
	event *adk.TypedAgentEvent[*schema.Message],
	runID string,
	ac *auth.AuthContext,
	threadID string,
) bool {
	logger.Debugf("[chat] interrupt event: agentName=%q totalContexts=%d", event.AgentName, len(event.Action.Interrupted.InterruptContexts))
	interruptContext := rootInterruptContext(event.Action.Interrupted)
	if interruptContext == nil || interruptContext.ID == "" {
		sseWrite(c, "error", map[string]string{
			"code":    "invalid_approval_interrupt",
			"message": "approval interrupt has no resumable target",
		})
		return false
	}
	logger.Debugf("[chat] interrupt rootContext: id=%q infoType=%T", interruptContext.ID, interruptContext.Info)
	request, ok := hitl.ApprovalRequestFromInterruptInfo(interruptContext.Info)
	if ok {
		logger.Debugf("[chat] ApprovalRequestFromInterruptInfo ok: approvalID=%s tool=%s argsLen=%d", request.ApprovalID, request.ToolName, len(request.ToolArgs))
		// Remove the side-channel fallback once the authoritative Eino
		// interrupt context has been decoded.
		_, _ = hitl.TakePendingApprovalForToolCall(runID, request.ToolCallID)
	} else {
		logger.Debugf("[chat] ApprovalRequestFromInterruptInfo failed, trying TakePendingApproval(runID=%q)", runID)
		request, ok = hitl.TakePendingApproval(runID)
	}
	if !ok {
		sseWrite(c, "error", map[string]string{
			"code":    "missing_approval_binding",
			"message": "approval request is not bound to a tool call",
		})
		return false
	}
	payload := &hitl.InterruptPayload{
		ApprovalID: request.ApprovalID,
		RunID:      runID,
		OwnerID:    ac.UserID,
		UserID:     ac.UserID,
		OriginalCaller: hitl.CallerIdentity{
			UserID: ac.UserID, UserName: ac.UserName, Role: ac.Role, SessionID: ac.SessionID,
		},
		ThreadID:     threadID,
		InterruptID:  interruptContext.ID,
		ToolCallID:   request.ToolCallID,
		Question:     request.Description,
		Presentation: request.Presentation,
		Status:       hitl.ApprovalStatusPending,
		ToolName:     request.ToolName,
		ToolArgs:     request.ToolArgs,
	}
	if err := h.approvalStore.SavePayloadIndexed(c.Request.Context(), payload); err != nil {
		logger.Warnf("persist approval failed: approvalID=%s tool=%s runID=%s err=%v", payload.EffectiveApprovalID(), payload.ToolName, runID, err)
		sseWrite(c, "error", map[string]string{
			"code":    "approval_persist_failed",
			"message": "failed to persist approval request",
		})
		return false
	}

	sseWrite(c, "interrupted", map[string]any{
		"run_id":            payload.EffectiveApprovalID(),
		"approval_id":       payload.EffectiveApprovalID(),
		"checkpoint_run_id": runID,
		"description":       request.Description,
		"presentation":      request.Presentation,
	})
	return true
}
