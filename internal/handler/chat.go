package handler

import (
	"encoding/json"
	"fmt"
	"net/http"

	"basic_agent/internal/auth"
	"basic_agent/internal/ctxmgr"
	"basic_agent/internal/hitl"
	"basic_agent/internal/memory"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
	"github.com/gin-gonic/gin"
)

// ChatHandler 聊天相关 API
type ChatHandler struct {
	runner          *adk.Runner
	memoryStore     memory.MemoryStore
	checkpointStore memory.CheckpointStore
	approvalStore   *hitl.ApprovalStore
	tokenCounter    ctxmgr.TokenCounter
	summarizer      *ctxmgr.Summarizer
	maxMessages     int
	maxTokens       int
}

// NewChatHandler 创建聊天处理器
func NewChatHandler(runner *adk.Runner, memoryStore memory.MemoryStore, checkpointStore memory.CheckpointStore, approvalStore *hitl.ApprovalStore, tokenCounter ctxmgr.TokenCounter, summarizer *ctxmgr.Summarizer) *ChatHandler {
	return &ChatHandler{
		runner:          runner,
		memoryStore:     memoryStore,
		checkpointStore: checkpointStore,
		approvalStore:   approvalStore,
		tokenCounter:    tokenCounter,
		summarizer:      summarizer,
		maxMessages:     50,
		maxTokens:       8000,
	}
}

type sendRequest struct {
	Message  string `json:"message" binding:"required"`
	ThreadID string `json:"thread_id"`
}

// Send 发送消息 (SSE 流式)
func (h *ChatHandler) Send(c *gin.Context) {
	var req sendRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "消息不能为空"})
		return
	}

	ac := c.MustGet("auth_context").(*auth.AuthContext)
	threadID := req.ThreadID
	if threadID == "" {
		threadID = fmt.Sprintf("%s_%s", ac.UserID, "default")
	}

	// 加载历史消息
	cp, err := h.checkpointStore.Load(c.Request.Context(), threadID)
	if err != nil {
		cp = &memory.Checkpoint{ThreadID: threadID, Messages: []*schema.Message{}, State: map[string]any{}}
	}

	// 加载长期记忆，注入 system prompt
	memories, _ := h.memoryStore.List(c.Request.Context(), ac.UserID)
	systemContent := "你是一个智能助手，请用中文回答问题。"
	if len(memories) > 0 {
		memJSON, _ := json.Marshal(memories)
		systemContent += fmt.Sprintf("\n\n用户偏好: %s", string(memJSON))
	}

	// 构建消息列表
	var messages []*schema.Message
	messages = append(messages, schema.SystemMessage(systemContent))
	messages = append(messages, cp.Messages...)
	messages = append(messages, schema.UserMessage(req.Message))

	// 上下文管理：先尝试摘要压缩，再裁剪
	if h.summarizer != nil {
		compressed, err := h.summarizer.CompressIfNeeded(c.Request.Context(), messages, h.maxTokens, h.tokenCounter)
		if err == nil {
			messages = compressed
		}
	}
	messages = ctxmgr.TrimByMessageCount(messages, h.maxMessages)
	trimmed, err := ctxmgr.TrimByTokenCount(messages, h.maxTokens, h.tokenCounter)
	if err == nil {
		messages = trimmed
	}

	// 注入 AuthContext
	ctx := auth.WithAuthContext(c.Request.Context(), ac)

	// SSE 流式响应
	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-cache")
	c.Header("Connection", "keep-alive")

	// 使用 WithCheckPointID 使每次运行有可追踪的 ID
	runID := fmt.Sprintf("run_%s_%d", threadID, cp.UpdatedAt)
	iter := h.runner.Run(ctx, messages, adk.WithCheckPointID(runID))

	var fullContent string
	for {
		event, ok := iter.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			errMsg := fmt.Sprintf("错误: %v", event.Err)
			c.SSEvent("error", errMsg)
			break
		}
		// 处理模型输出
		if event.Output != nil && event.Output.MessageOutput != nil {
			msg, _ := event.Output.MessageOutput.GetMessage()
			if msg != nil && msg.Content != "" {
				fullContent += msg.Content
				data, _ := json.Marshal(map[string]string{"content": msg.Content})
				fmt.Fprintf(c.Writer, "event: token\ndata: %s\n\n", string(data))
				c.Writer.(http.Flusher).Flush()
			}
		}
		// 处理中断事件——保存到 ApprovalStore 供审批页面展示
		if event.Action != nil && event.Action.Interrupted != nil {
			interruptData := event.Action.Interrupted.Data
			question, toolName, toolArgs := extractInterruptInfo(interruptData)

			// 保存到审批队列
			payload := &hitl.InterruptPayload{
				RunID:    runID,
				Question: question,
				ToolName: toolName,
				ToolArgs: toolArgs,
				Status:   "pending",
			}
			_ = h.approvalStore.SavePayloadIndexed(c.Request.Context(), payload)

			// 通知前端
			data, _ := json.Marshal(map[string]any{
				"run_id":    runID,
				"question":  question,
				"tool_name": toolName,
				"tool_args": toolArgs,
			})
			fmt.Fprintf(c.Writer, "event: interrupted\ndata: %s\n\n", string(data))
			c.Writer.(http.Flusher).Flush()
		}
	}

	// 保存历史
	cp.Messages = append(cp.Messages, schema.UserMessage(req.Message))
	if fullContent != "" {
		cp.Messages = append(cp.Messages, schema.AssistantMessage(fullContent, nil))
	}
	_ = h.checkpointStore.Save(c.Request.Context(), threadID, cp)

	fmt.Fprintf(c.Writer, "event: done\ndata: {}\n\n")
	c.Writer.(http.Flusher).Flush()
}

// extractInterruptInfo 从中断数据中提取结构化信息
func extractInterruptInfo(data any) (question, toolName, toolArgs string) {
	m, ok := data.(map[string]any)
	if !ok {
		question = fmt.Sprintf("%v", data)
		return
	}
	if q, ok := m["question"].(string); ok {
		question = q
	}
	if t, ok := m["tool_name"].(string); ok {
		toolName = t
	}
	if a, ok := m["tool_args"].(string); ok {
		toolArgs = a
	}
	return
}

// History 聊天历史
func (h *ChatHandler) History(c *gin.Context) {
	threadID := c.Param("threadId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	cp, err := h.checkpointStore.Load(c.Request.Context(), threadID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 验证隔离：只能看自己的
	if cp.ThreadID != "" && !isOwner(cp.ThreadID, ac.UserID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问"})
		return
	}

	var msgs []map[string]string
	for _, m := range cp.Messages {
		msgs = append(msgs, map[string]string{
			"role":    string(m.Role),
			"content": m.Content,
		})
	}
	c.JSON(http.StatusOK, gin.H{"messages": msgs})
}

func isOwner(threadID, userID string) bool {
	return len(threadID) > len(userID) && threadID[:len(userID)] == userID
}
