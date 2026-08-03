package handler

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"

	"basic_agent/internal/auth"
	"basic_agent/internal/logger"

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
	createMu     sync.Mutex // 序列化用户创建，防止并发注册生成重复 ID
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
	User      *userPublicInfo `json:"user"`
	SessionID string          `json:"session_id"`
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
		// 用户不存在时也执行 bcrypt，消除时序侧信道（用户枚举攻击）。
		// _ = auth.CheckPassword 的耗时与正常校验相当（~100ms），
		// 使攻击者无法通过响应时间差异判断用户名是否存在。
		_ = auth.CheckPassword(req.Password, "$2a$10$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA")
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
	c.JSON(http.StatusOK, loginResponse{User: toPublicInfo(user), SessionID: sess.ID})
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

	// 生成自增 ID（加锁防止并发注册产生重复 ID）
	h.createMu.Lock()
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
		h.createMu.Unlock()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "密码处理失败"})
		return
	}

	// 创建用户，默认 visitor 角色
	user := &auth.User{ID: newID, Name: req.Username, Password: hashedPwd, Role: "visitor"}
	if err := h.userStore.Create(c.Request.Context(), user); err != nil {
		h.createMu.Unlock()
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	h.createMu.Unlock()

	// 自动登录
	sess, err := h.sessionStore.Create(c.Request.Context(), user.ID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "注册成功但自动登录失败"})
		return
	}

	setSessionCookie(c, sess.ID, 3600)
	c.JSON(http.StatusCreated, loginResponse{User: toPublicInfo(user), SessionID: sess.ID})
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
	user, err := h.userStore.GetByID(c.Request.Context(), authCtx.UserID)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "用户不存在"})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"id":   user.ID,
		"name": user.Name,
		"role": user.Role,
	})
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

	// 生成自增 ID（加锁防止并发创建产生重复 ID）
	h.createMu.Lock()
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
		h.createMu.Unlock()
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	h.createMu.Unlock()
	c.JSON(http.StatusCreated, toPublicInfo(user))
}

type updateRoleRequest struct {
	Role string `json:"role" binding:"required"`
}

type updateRoleResponse struct {
	Message       string          `json:"message"`
	User          *userPublicInfo `json:"user"`
	IsCurrentUser bool            `json:"is_current_user"`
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
	// 角色变更后删除该用户的其他会话，强制重新登录。
	// 否则降级后的用户在旧 Session TTL 窗口内仍以高权限操作。
	// 修改的是自身角色时保留当前会话：角色在每次请求中从存储重新解析，
	// 当前会话立即以新角色生效，前端可即时同步 UI，无需重新登录。
	ac := auth.GetAuthContext(c.Request.Context())
	isCurrentUser := ac != nil && ac.UserID == userID
	if isCurrentUser {
		if err := h.sessionStore.DeleteByUserExcept(c.Request.Context(), userID, ac.SessionID); err != nil {
			logger.Warnf("failed to delete other sessions for user %s after role change: %v", userID, err)
		}
	} else {
		if err := h.sessionStore.DeleteByUser(c.Request.Context(), userID); err != nil {
			// 非关键：删除失败不影响角色更新本身，仅记录警告
			logger.Warnf("failed to delete sessions for user %s after role change: %v", userID, err)
		}
	}
	updatedUser, err := h.userStore.GetByID(c.Request.Context(), userID)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "读取更新后的用户失败"})
		return
	}
	c.JSON(http.StatusOK, updateRoleResponse{
		Message:       "角色已更新",
		User:          toPublicInfo(updatedUser),
		IsCurrentUser: isCurrentUser,
	})
}
