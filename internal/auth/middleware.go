package auth

import (
	"context"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
)

// ACLInterceptor 框架统一拦截——集中校验逻辑，新增工具无需手写校验。
// When a ToolMetaProvider is available, it derives the decision from ToolMeta
// flags; otherwise it falls back to the static rolePermissions map.
// If an overrideStore is supplied, admin-configured overrides take precedence.
func ACLInterceptor(ctx context.Context, toolName string, metaProvider ...ToolMetaProvider) error {
	ac := GetAuthContext(ctx)
	if ac == nil {
		return ErrUnauthorized
	}

	var provider ToolMetaProvider
	if len(metaProvider) > 0 && metaProvider[0] != nil {
		provider = metaProvider[0]
	}

	if !EffectivePermission(ctx, ac.Role, toolName, provider, nil) {
		return &PermissionDeniedError{
			Tool: toolName, Role: ac.Role,
			Msg: "您没有权限调用工具 " + toolName,
		}
	}
	return nil
}

// ACLInterceptorWithOverrides is like ACLInterceptor but also consults an
// admin-configured override store. Overrides take precedence over the
// meta-driven and static map logic.
func ACLInterceptorWithOverrides(ctx context.Context, toolName string, metaProvider ToolMetaProvider, overrideStore ToolPermissionStore) error {
	ac := GetAuthContext(ctx)
	if ac == nil {
		return ErrUnauthorized
	}

	if !EffectivePermission(ctx, ac.Role, toolName, metaProvider, overrideStore) {
		return &PermissionDeniedError{
			Tool: toolName, Role: ac.Role,
			Msg: "您没有权限调用工具 " + toolName,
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
	user, err := userStore.GetByID(ctx, sess.UserID)
	if err != nil {
		return nil, false
	}
	return user, true
}
