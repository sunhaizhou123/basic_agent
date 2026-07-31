package handler

import (
	"net/http"

	"basic_agent/internal/auth"
	"basic_agent/internal/task"

	"github.com/gin-gonic/gin"
)

// TaskHandler 任务追踪 API
type TaskHandler struct {
	store task.TaskStore
}

// NewTaskHandler 创建任务 API 处理器
func NewTaskHandler(store task.TaskStore) *TaskHandler {
	return &TaskHandler{store: store}
}

// ListTasks 列出当前用户的任务
func (h *TaskHandler) ListTasks(c *gin.Context) {
	userID := ""
	if ac, ok := c.MustGet("auth_context").(*auth.AuthContext); ok {
		userID = ac.UserID
	}
	tasks := h.store.List(c.Request.Context(), userID)
	c.JSON(http.StatusOK, gin.H{"tasks": tasks})
}

// CreateTask 创建任务
func (h *TaskHandler) CreateTask(c *gin.Context) {
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	var req struct {
		Subject     string         `json:"subject" binding:"required"`
		Description string         `json:"description"`
		ActiveForm  string         `json:"active_form"`
		Metadata    map[string]any `json:"metadata"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	t := &task.Task{
		Subject:     req.Subject,
		Description: req.Description,
		ActiveForm:  req.ActiveForm,
		Status:      "pending",
		Metadata:    req.Metadata,
		UserID:      ac.UserID, // 从 AuthContext 设置 owner
	}
	if err := h.store.Create(c.Request.Context(), t); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, t)
}

// GetTask 获取任务详情（需验证 userID）
func (h *TaskHandler) GetTask(c *gin.Context) {
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	id := c.Param("id")
	t, err := h.store.Get(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	// 用户隔离：只有 owner 或 admin 才能查看
	if ac.Role != "admin" && t.UserID != ac.UserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问该任务"})
		return
	}
	c.JSON(http.StatusOK, t)
}

// UpdateTask 更新任务（需验证 userID）
func (h *TaskHandler) UpdateTask(c *gin.Context) {
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	id := c.Param("id")
	t, err := h.store.Get(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	// 用户隔离：只有 owner 或 admin 才能修改
	if ac.Role != "admin" && t.UserID != ac.UserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权修改该任务"})
		return
	}

	var req struct {
		Status       string   `json:"status"`
		Subject      string   `json:"subject"`
		Owner        string   `json:"owner"`
		AddBlockedBy []string `json:"add_blocked_by"`
		AddBlocks    []string `json:"add_blocks"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if req.Status != "" {
		t.Status = req.Status
	}
	if req.Subject != "" {
		t.Subject = req.Subject
	}
	if req.Owner != "" {
		t.Owner = req.Owner
	}
	if len(req.AddBlockedBy) > 0 {
		t.BlockedBy = append(t.BlockedBy, req.AddBlockedBy...)
	}
	if len(req.AddBlocks) > 0 {
		t.Blocks = append(t.Blocks, req.AddBlocks...)
	}
	if err := h.store.Update(c.Request.Context(), t); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, t)
}

// DeleteTask 删除任务（需验证 userID）
func (h *TaskHandler) DeleteTask(c *gin.Context) {
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	id := c.Param("id")
	t, err := h.store.Get(c.Request.Context(), id)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	// 用户隔离：只有 owner 或 admin 才能删除
	if ac.Role != "admin" && t.UserID != ac.UserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权删除该任务"})
		return
	}
	if err := h.store.Delete(c.Request.Context(), id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已删除"})
}
