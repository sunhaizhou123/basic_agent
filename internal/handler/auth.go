package handler

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"basic_agent/internal/auth"

	"github.com/gin-gonic/gin"
)

// alphanumericRegexp 用户名和密码只允许英文字母和数字
var alphanumericRegexp = regexp.MustCompile(`^[a-zA-Z0-9]+$`)

func validateNewCredentials(username, password string) string {
	if !alphanumericRegexp.MatchString(username) || len(username) > 64 {
		return "用户名只能包含英文字母和数字，且长度不能超过 64"
	}
	if !alphanumericRegexp.MatchString(password) || len(password) < 6 || len(password) > 72 {
		return "密码只能包含 6-72 个英文字母和数字"
	}
	return ""
}

func setSessionCookie(c *gin.Context, value string, maxAge int) {
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie("session_id", value, maxAge, "/", "", c.Request.TLS != nil, true)
}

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
	SessionID string          `json:"session_id"`
	User      *userPublicInfo `json:"user"`
}

type userPublicInfo struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Role string `json:"role"`
}

func toPublicInfo(u *auth.User) *userPublicInfo {
	return &userPublicInfo{ID: u.ID, Name: u.Name, Role: u.Role}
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

	if !auth.CheckPassword(req.Password, user.Password) {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "用户名或密码错误"})
		return
	}

	sess, err := h.sessionStore.Create(c.Request.Context(), user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "创建会话失败"})
		return
	}

	setSessionCookie(c, sess.ID, 3600)
	c.JSON(http.StatusOK, loginResponse{SessionID: sess.ID, User: toPublicInfo(user)})
}

type registerRequest struct {
	Username string `json:"username" binding:"required"`
	Password string `json:"password" binding:"required"`
}

// Register 注册 → 注册成功后自动登录
func (h *AuthHandler) Register(c *gin.Context) {
	var req registerRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "用户名和密码不能为空"})
		return
	}

	if message := validateNewCredentials(req.Username, req.Password); message != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": message})
		return
	}

	// admin 为系统预置唯一管理员，不可通过注册创建
	if strings.EqualFold(req.Username, "admin") {
		c.JSON(http.StatusForbidden, gin.H{"error": "该用户名不可用"})
		return
	}

	// 检查用户名是否已存在
	if _, err := h.userStore.GetByName(c.Request.Context(), req.Username); err == nil {
		c.JSON(http.StatusConflict, gin.H{"error": "用户名已存在"})
		return
	}

	// 生成自增 ID（数值比较避免字符串排序问题）
	users := h.userStore.List(c.Request.Context())
	maxID := 0
	for _, u := range users {
		var id int
		fmt.Sscanf(u.ID, "%d", &id)
		if id > maxID {
			maxID = id
		}
	}
	newID := fmt.Sprintf("%d", maxID+1)

	// 哈希密码
	hashedPwd, err := auth.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码处理失败"})
		return
	}

	// 创建用户，默认 visitor 角色
	user := &auth.User{ID: newID, Name: req.Username, Password: hashedPwd, Role: "visitor"}
	if err := h.userStore.Create(c.Request.Context(), user); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}

	// 自动登录
	sess, err := h.sessionStore.Create(c.Request.Context(), user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "注册成功但自动登录失败"})
		return
	}

	setSessionCookie(c, sess.ID, 3600)
	c.JSON(http.StatusCreated, loginResponse{SessionID: sess.ID, User: toPublicInfo(user)})
}

// Logout 登出
func (h *AuthHandler) Logout(c *gin.Context) {
	sess, _ := c.Get("session")
	if s, ok := sess.(*auth.Session); ok {
		_ = h.sessionStore.Delete(c.Request.Context(), s.ID)
	}
	setSessionCookie(c, "", -1)
	c.JSON(http.StatusOK, gin.H{"message": "已登出"})
}

// Me 当前用户信息（不返回密码哈希）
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
			c.JSON(http.StatusOK, gin.H{
				"id":   u.ID,
				"name": u.Name,
				"role": u.Role,
			})
			return
		}
	}
	c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
}

// ListUsers 用户列表 (admin) —— 不返回密码哈希
func (h *AuthHandler) ListUsers(c *gin.Context) {
	users := h.userStore.List(c.Request.Context())
	var public []*userPublicInfo
	for _, u := range users {
		public = append(public, toPublicInfo(u))
	}
	if public == nil {
		public = []*userPublicInfo{}
	}
	c.JSON(http.StatusOK, public)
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
	if message := validateNewCredentials(req.Name, req.Password); message != "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": message})
		return
	}
	if !auth.IsValidRole(req.Role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid role"})
		return
	}

	// 哈希密码
	hashedPwd, err := auth.HashPassword(req.Password)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码处理失败"})
		return
	}

	// 生成自增 ID
	users := h.userStore.List(c.Request.Context())
	maxID := 0
	for _, u := range users {
		var id int
		fmt.Sscanf(u.ID, "%d", &id)
		if id > maxID {
			maxID = id
		}
	}
	newID := fmt.Sprintf("%d", maxID+1)
	user := &auth.User{ID: newID, Name: req.Name, Password: hashedPwd, Role: req.Role}
	if err := h.userStore.Create(c.Request.Context(), user); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, toPublicInfo(user))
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
	if !auth.IsValidRole(req.Role) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid role"})
		return
	}

	if err := h.userStore.UpdateRole(c.Request.Context(), userID, req.Role); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "角色已更新"})
}
