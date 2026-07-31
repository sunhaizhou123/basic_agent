package auth

import "context"

type contextKey string

const authContextKey contextKey = "auth_context"

// AuthContext 沿调用链透传，对 LLM 隐藏，对工具与节点可见
type AuthContext struct {
	TenantID  string
	UserID    string
	UserName  string
	Role      string
	SessionID string
}

// WithAuthContext 将 AuthContext 注入 context
func WithAuthContext(ctx context.Context, ac *AuthContext) context.Context {
	return context.WithValue(ctx, authContextKey, ac)
}

// GetAuthContext 从 context 中提取 AuthContext
func GetAuthContext(ctx context.Context) *AuthContext {
	ac, _ := ctx.Value(authContextKey).(*AuthContext)
	return ac
}
