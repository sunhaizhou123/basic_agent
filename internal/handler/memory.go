package handler

import (
	"net/http"

	"basic_agent/internal/auth"
	"basic_agent/internal/memory"

	"github.com/gin-gonic/gin"
)

// MemoryHandler 记忆管理相关 API
type MemoryHandler struct {
	memoryStore memory.MemoryStore
}

// NewMemoryHandler 创建记忆处理器
func NewMemoryHandler(memoryStore memory.MemoryStore) *MemoryHandler {
	return &MemoryHandler{memoryStore: memoryStore}
}

// GetMemory 读取长期记忆
func (h *MemoryHandler) GetMemory(c *gin.Context) {
	userID := c.Param("userId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	// 隔离检查：只能读自己的记忆（admin 例外）
	if ac.Role != "admin" && ac.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权访问他人记忆"})
		return
	}

	memories, err := h.memoryStore.List(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, memories)
}

type putMemoryRequest struct {
	Key   string `json:"key" binding:"required"`
	Value string `json:"value" binding:"required"`
}

// PutMemory 写入长期记忆
func (h *MemoryHandler) PutMemory(c *gin.Context) {
	userID := c.Param("userId")
	ac := c.MustGet("auth_context").(*auth.AuthContext)

	// 隔离检查
	if ac.Role != "admin" && ac.UserID != userID {
		c.JSON(http.StatusForbidden, gin.H{"error": "无权修改他人记忆"})
		return
	}

	var req putMemoryRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}

	if err := h.memoryStore.Put(c.Request.Context(), userID, req.Key, req.Value); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "已保存"})
}
