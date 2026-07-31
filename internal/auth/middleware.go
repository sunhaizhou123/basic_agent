package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// ACLInterceptor 框架统一拦截——集中校验逻辑，新增工具无需手写校验
func ACLInterceptor(ctx context.Context, toolName string) error {
	ac := GetAuthContext(ctx)
	if ac == nil {
		return ErrUnauthorized
	}
	if !HasPermission(ac.Role, toolName) {
		return &PermissionDeniedError{
			Tool: toolName,
			Role: ac.Role,
			Msg:  "您没有权限调用工具 " + toolName,
		}
	}
	return nil
}

// AuthMiddleware Gin 中间件：校验 sessionId 合法性
func AuthMiddleware(store SessionStore, userStore UserStore) gin.HandlerFunc {
	return func(c *gin.Context) {
		token := extractToken(c)
		if token == "" {
			c.JSON(http.StatusUnauthorized, gin.H{"error": ErrUnauthorized.Error()})
			c.Abort()
			return
		}

		sess, err := store.Get(c.Request.Context(), token)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{"error": err.Error()})
			c.Abort()
			return
		}

		// 查找用户角色
		user, ok := findUserBySession(userStore, c.Request.Context(), sess)
		if !ok {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "用户不存在"})
			c.Abort()
			return
		}

		// 滑动续期：刷新 Cookie maxAge，与服务端续期同步
		c.SetSameSite(http.SameSiteLaxMode)
		c.SetCookie("session_id", token, 3600, "/", "", c.Request.TLS != nil, true)

		ac := &AuthContext{
			TenantID:  user.TenantID,
			UserID:    user.ID,
			UserName:  user.Name,
			Role:      user.Role,
			SessionID: sess.ID,
		}
		if ac.TenantID == "" {
			ac.TenantID = "default"
		}
		ctx := WithAuthContext(c.Request.Context(), ac)
		c.Request = c.Request.WithContext(ctx)
		c.Set("auth_context", ac)
		c.Set("session", sess)
		c.Next()
	}
}

func extractToken(c *gin.Context) string {
	header := strings.TrimSpace(c.GetHeader("Authorization"))
	if header != "" {
		const prefix = "Bearer "
		if strings.HasPrefix(header, prefix) {
			if token := strings.TrimSpace(strings.TrimPrefix(header, prefix)); token != "" {
				return token
			}
		}
	}
	token, _ := c.Cookie("session_id")
	return token
}

func findUserBySession(userStore UserStore, ctx context.Context, sess *Session) (*User, bool) {
	users := userStore.List(ctx)
	for _, u := range users {
		if u.ID == sess.UserID {
			return u, true
		}
	}
	return nil, false
}
