package auth

import "fmt"

// AuthError 认证相关错误
type AuthError struct {
	Message string
}

func (e *AuthError) Error() string { return e.Message }

// ErrUnauthorized 未认证错误
var ErrUnauthorized = &AuthError{Message: "未认证，请先登录"}

// ErrSessionInvalid 会话无效错误
var ErrSessionInvalid = &AuthError{Message: "会话无效或已过期"}

// PermissionDeniedError 权限不足错误
type PermissionDeniedError struct {
	Tool string
	Role string
	Msg  string
}

func (e *PermissionDeniedError) Error() string {
	return fmt.Sprintf("权限不足: %s (角色=%s, 工具=%s)", e.Msg, e.Role, e.Tool)
}
