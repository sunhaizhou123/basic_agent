package handler

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"time"

	"basic_agent/internal/auth"
	"basic_agent/internal/logger"
	checkpoint "basic_agent/internal/memory/checkpoint"
	domain "basic_agent/internal/memory/domain"

	"github.com/cloudwego/eino/schema"
	"github.com/gin-gonic/gin"
)

// threadInfo 线程摘要信息
type threadInfo struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Pinned    bool   `json:"pinned"`
	Archived  bool   `json:"archived"`
	UpdatedAt int64  `json:"updated_at"`
}

// ContextInfo returns current context token usage for a thread
func (h *ChatHandler) ContextInfo(c *gin.Context) {
	threadID := c.Param("threadId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	if !isOwner(threadID, ac.UserID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问"})
		return
	}
	owned, err := h.storedThreadOwnedBy(c.Request.Context(), ac.UserID, threadID)
	if err != nil {
		logger.Debugf("verify context thread owner: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load context"})
		return
	}
	if !owned {
		c.JSON(http.StatusNotFound, gin.H{"error": "thread not found"})
		return
	}

	cp, err := h.checkpointStore.Load(c.Request.Context(), ac.UserID, threadID)
	if err != nil {
		logger.Debugf("load context checkpoint: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load context"})
		return
	}

	var messages []*schema.Message
	messages = append(messages, schema.SystemMessage(""))
	messages = append(messages, cp.Messages...)
	tokens, err := h.tokenCounter.CountMessages(messages)
	if err != nil {
		logger.Debugf("count context tokens: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to count context tokens"})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"tokens":     tokens,
		"max_tokens": h.maxTokens,
		"source":     "estimated",
	})
}

// History 聊天历史
func (h *ChatHandler) History(c *gin.Context) {
	threadID := c.Param("threadId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	if !isOwner(threadID, ac.UserID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问"})
		return
	}
	owned, err := h.storedThreadOwnedBy(c.Request.Context(), ac.UserID, threadID)
	if err != nil {
		logger.Debugf("verify history thread owner: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load conversation"})
		return
	}
	if !owned {
		c.JSON(http.StatusNotFound, gin.H{"error": "thread not found"})
		return
	}

	cp, err := h.checkpointStore.Load(c.Request.Context(), ac.UserID, threadID)
	if err != nil {
		logger.Debugf("load history checkpoint: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to load conversation"})
		return
	}

	var msgs []map[string]any
	for _, m := range cp.Messages {
		entry := map[string]any{
			"role":    string(m.Role),
			"content": m.Content,
		}
		// 多模态消息
		if len(m.UserInputMultiContent) > 0 {
			imgCount := 0
			for _, part := range m.UserInputMultiContent {
				if part.Type == schema.ChatMessagePartTypeImageURL {
					imgCount++
				}
			}
			if imgCount > 0 {
				entry["has_images"] = true
				entry["image_count"] = imgCount
			}
		}
		if m.Content != "" && (strings.Contains(m.Content, "--- 文件:") || strings.Contains(m.Content, "[文件 ")) {
			entry["has_documents"] = true
		}
		// 包含 tool_calls 的消息
		if len(m.ToolCalls) > 0 {
			entry["has_tool_calls"] = true
		}
		// tool result 消息
		if m.Role == schema.Tool {
			entry["tool_call_id"] = m.ToolCallID
		}
		msgs = append(msgs, entry)
	}
	c.JSON(http.StatusOK, gin.H{"messages": msgs})
}

// ListThreads 返回当前用户的所有线程
func (h *ChatHandler) ListThreads(c *gin.Context) {
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	rows, err := h.db.QueryContext(c.Request.Context(),
		"SELECT id, title, pinned, archived, updated_at FROM threads WHERE user_id = ? ORDER BY pinned DESC, updated_at DESC",
		ac.UserID,
	)
	if err != nil {
		logger.Debugf("query thread list: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list threads"})
		return
	}
	defer rows.Close()

	var threads []threadInfo
	for rows.Next() {
		var t threadInfo
		var pinned, archived int
		if err := rows.Scan(&t.ID, &t.Title, &pinned, &archived, &t.UpdatedAt); err != nil {
			logger.Debugf("scan thread list row: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list threads"})
			return
		}
		t.Pinned = pinned == 1
		t.Archived = archived == 1
		threads = append(threads, t)
	}
	if err := rows.Err(); err != nil {
		logger.Debugf("iterate thread list: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to list threads"})
		return
	}
	if threads == nil {
		threads = []threadInfo{}
	}
	c.JSON(http.StatusOK, threads)
}

// CreateThread 创建新线程
func (h *ChatHandler) CreateThread(c *gin.Context) {
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	threadID := fmt.Sprintf("%s_%d", ac.UserID, time.Now().UnixMilli())

	_, err := h.db.ExecContext(c.Request.Context(),
		"INSERT INTO threads (id, user_id, title, pinned, created_at, updated_at) VALUES (?, ?, '新对话', 0, ?, ?)",
		threadID, ac.UserID, time.Now().Unix(), time.Now().Unix(),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"thread_id": threadID, "title": "新对话"})
}

// UpdateThread 更新线程元信息（标题/置顶）
func (h *ChatHandler) UpdateThread(c *gin.Context) {
	threadID := c.Param("threadId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	if !isOwner(threadID, ac.UserID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权操作"})
		return
	}

	var req struct {
		Title     *string `json:"title"`
		Pinned    *bool   `json:"pinned"`
		Archived  *bool   `json:"archived"`
		ProjectID string  `json:"project_id"`
		AgentID   string  `json:"agent_id"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}

	var updates []string
	var args []any
	if req.Title != nil {
		updates = append(updates, "title = ?")
		args = append(args, *req.Title)
	}
	if req.Pinned != nil {
		pinned := 0
		if *req.Pinned {
			pinned = 1
		}
		updates = append(updates, "pinned = ?")
		args = append(args, pinned)
	}
	if req.Archived != nil {
		archived := 0
		if *req.Archived {
			archived = 1
		}
		updates = append(updates, "archived = ?")
		args = append(args, archived)
	}
	if len(updates) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "没有可更新的字段"})
		return
	}

	updates = append(updates, "updated_at = ?")
	args = append(args, time.Now().Unix(), threadID, ac.UserID)
	result, err := h.db.ExecContext(
		c.Request.Context(),
		"UPDATE threads SET "+strings.Join(updates, ", ")+" WHERE id = ? AND user_id = ?",
		args...,
	)
	if err != nil {
		logger.Debugf("update thread: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update thread"})
		return
	}
	affected, err := result.RowsAffected()
	if err == nil && affected > 0 && req.Archived != nil && h.longTermMemory != nil {
		if archiveErr := h.longTermMemory.ArchiveSession(c.Request.Context(), domain.Scope{
			TenantID: tenantID(ac), UserID: ac.UserID, ProjectID: req.ProjectID,
			AgentID: req.AgentID, SessionID: threadID, Scope: domain.ScopeSession,
		}, *req.Archived); archiveErr != nil {
			logger.Warnf("failed to update memory archive state thread=%s", threadID)
		}
	}
	if err != nil {
		logger.Debugf("inspect thread update result: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to update thread"})
		return
	}
	if affected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "thread not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已更新"})
}

// DeleteThread 删除线程
func (h *ChatHandler) DeleteThread(c *gin.Context) {
	threadID := c.Param("threadId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	if !isOwner(threadID, ac.UserID) {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权操作"})
		return
	}

	result, err := h.db.ExecContext(
		c.Request.Context(),
		"DELETE FROM threads WHERE id = ? AND user_id = ?",
		threadID,
		ac.UserID,
	)
	if err != nil {
		logger.Debugf("delete thread row: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete conversation"})
		return
	}
	affected, err := result.RowsAffected()
	if err != nil {
		logger.Debugf("inspect thread delete result: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete conversation"})
		return
	}
	if affected == 0 {
		c.JSON(http.StatusNotFound, gin.H{"error": "thread not found"})
		return
	}
	if err := h.checkpointStore.Delete(c.Request.Context(), ac.UserID, threadID); err != nil {
		logger.Debugf("delete thread checkpoint: %v", err)
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to delete conversation"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已删除"})
}

func isOwner(threadID, userID string) bool {
	// threadID 格式为 "{userID}_{rest}"，必须精确匹配分隔符
	// 避免前缀匹配：userID="1" 不应匹配 threadID="10_xxx"
	if len(threadID) <= len(userID) {
		return false
	}
	return threadID[:len(userID)] == userID && threadID[len(userID)] == '_'
}

func (h *ChatHandler) storedThreadOwnedBy(ctx context.Context, userID, threadID string) (bool, error) {
	var marker int
	err := h.db.QueryRowContext(
		ctx,
		"SELECT 1 FROM threads WHERE id = ? AND user_id = ?",
		threadID,
		userID,
	).Scan(&marker)
	switch err {
	case nil:
		return true, nil
	case sql.ErrNoRows:
		return false, nil
	default:
		return false, fmt.Errorf("verify thread owner: %w", err)
	}
}

// SaveResumeResult 实现 ResumeSaver 接口，将审批后的助手回复和工具中间消息保存到 checkpoint
func (h *ChatHandler) SaveResumeResult(threadID string, content string, intermediates []*schema.Message) {
	// The legacy contract has no authenticated owner and cannot safely access a
	// checkpoint. HITLHandler uses SaveResumeResultForOwner for ChatHandler.
}

func (h *ChatHandler) SaveResumeResultForOwner(
	ctx context.Context,
	ownerID string,
	threadID string,
	content string,
	intermediates []*schema.Message,
) error {
	if ownerID == "" || threadID == "" {
		return checkpoint.ErrInvalidCheckpointScope
	}
	cp, err := h.checkpointStore.Load(ctx, ownerID, threadID)
	if err != nil {
		return err
	}
	cp.Messages = append(cp.Messages, intermediates...)
	if content != "" {
		cp.Messages = append(cp.Messages, schema.AssistantMessage(content, nil))
	}
	return h.checkpointStore.Save(ctx, ownerID, threadID, cp)
}
