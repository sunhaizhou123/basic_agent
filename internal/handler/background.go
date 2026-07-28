package handler

import (
	"net/http"

	"basic_agent/internal/auth"
	"basic_agent/internal/background"

	"github.com/gin-gonic/gin"
)

// BackgroundHandler 后台任务 API
type BackgroundHandler struct {
	mgr *background.Manager
}

// NewBackgroundHandler 创建后台任务 API 处理器
func NewBackgroundHandler(mgr *background.Manager) *BackgroundHandler {
	return &BackgroundHandler{mgr: mgr}
}

// ListBackgroundTasks 列出后台任务
func (h *BackgroundHandler) ListBackgroundTasks(c *gin.Context) {
	userID := ""
	if ac, ok := c.MustGet("auth_context").(*auth.AuthContext); ok {
		userID = ac.UserID
	}
	tasks := h.mgr.List(userID)
	c.JSON(http.StatusOK, gin.H{"tasks": tasks})
}

// GetBackgroundTask 获取后台任务输出（需验证 userID）
func (h *BackgroundHandler) GetBackgroundTask(c *gin.Context) {
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	id := c.Param("id")
	t, ok := h.mgr.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "任务不存在"})
		return
	}
	// 用户隔离：只有 owner 或 admin 才能查看
	if ac.Role != "admin" && t.UserID != ac.UserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问该任务"})
		return
	}
	c.JSON(http.StatusOK, t)
}

// StopBackgroundTask 停止后台任务（需验证 userID）
func (h *BackgroundHandler) StopBackgroundTask(c *gin.Context) {
	ac := c.MustGet("auth_context").(*auth.AuthContext)
	id := c.Param("id")
	t, ok := h.mgr.Get(id)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"error": "任务不存在"})
		return
	}
	// 用户隔离：只有 owner 或 admin 才能停止
	if ac.Role != "admin" && t.UserID != ac.UserID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权停止该任务"})
		return
	}
	if err := h.mgr.Stop(id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "任务已停止"})
}
