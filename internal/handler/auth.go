package handler

import (
	"fmt"
	"net/http"

	"basic_agent/internal/auth"

	"github.com/gin-gonic/gin"
)

// AuthHandler 认证相关 API
type AuthHandler struct {
	sessionStore auth.SessionStore
	userStore    auth.UserStore
}

// NewAuthHandler 创建认证处理器
func NewAuthHandler(sessionStore auth.SessionStore, userStore auth.UserStore) *AuthHandler {
	return &AuthHandler{sessionStore: sessionStore, userStore: userStore}
}

type loginRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

type loginResponse struct {
	SessionID string     `json:"session_id"`
	User      *auth.User `json:"user"`
}

// Login 登录 → sessionId
func (h *AuthHandler) Login(c *gin.Context) {
	var req loginRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "用户名和密码不能为空"})
		return
	}

	user, err := h.userStore.GetByName(c.Request.Context(), req.Username)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户名或密码错误"})
		return
	}

	if user.Password != req.Password {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户名或密码错误"})
		return
	}

	sess, err := h.sessionStore.Create(c.Request.Context(), user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建会话失败"})
		return
	}

	c.SetCookie("session_id", sess.ID, 3600, "/", "", false, true)
	c.JSON(http.StatusOK, loginResponse{SessionID: sess.ID, User: user})
}

// Logout 登出
func (h *AuthHandler) Logout(c *gin.Context) {
	sess, _ := c.Get("session")
	if s, ok := sess.(*auth.Session); ok {
		_ = h.sessionStore.Delete(c.Request.Context(), s.ID)
	}
	c.SetCookie("session_id", "", -1, "/", "", false, true)
	c.JSON(http.StatusOK, gin.H{"message": "已登出"})
}

// Me 当前用户信息
func (h *AuthHandler) Me(c *gin.Context) {
	ac, _ := c.Get("auth_context")
	if ac == nil {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "未登录"})
		return
	}
	authCtx := ac.(*auth.AuthContext)
	users := h.userStore.List(c.Request.Context())
	for _, u := range users {
		if u.ID == authCtx.UserID {
			c.JSON(http.StatusOK, u)
			return
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
}

// ListUsers 用户列表 (admin)
func (h *AuthHandler) ListUsers(c *gin.Context) {
	users := h.userStore.List(c.Request.Context())
	c.JSON(http.StatusOK, users)
}

type createUserRequest struct {
	Name     string `json:"name" binding:"required"`
	Password string `json:"password" binding:"required"`
	Role     string `json:"role" binding:"required"`
}

// CreateUser 创建用户 (admin)
func (h *AuthHandler) CreateUser(c *gin.Context) {
	var req createUserRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}

	ac := c.MustGet("auth_context").(*auth.AuthContext)
	if ac.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"error": "只有管理员可以创建用户"})
		return
	}

	users := h.userStore.List(c.Request.Context())
	newID := fmt.Sprintf("%d", len(users)+1)
	user := &auth.User{ID: newID, Name: req.Name, Password: req.Password, Role: req.Role}
	if err := h.userStore.Create(c.Request.Context(), user); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, user)
}

type updateRoleRequest struct {
	Role string `json:"role" binding:"required"`
}

// UpdateRole 修改角色 (admin)
func (h *AuthHandler) UpdateRole(c *gin.Context) {
	userID := c.Param("id")
	var req updateRoleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "参数错误"})
		return
	}

	if err := h.userStore.UpdateRole(c.Request.Context(), userID, req.Role); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "角色已更新"})
}
