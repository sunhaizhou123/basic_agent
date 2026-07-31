package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"basic_agent/internal/auth"
)

// sessionStore 全局会话存储（由 main.go 通过 SetSessionStore 注入）
var sessionStore auth.SessionStore

// SetSessionStore 设置会话存储（由 main.go 初始化时调用）
func SetSessionStore(store auth.SessionStore) {
	sessionStore = store
}

// ListSessionsParams 列出会话参数（仅管理员可用）
type ListSessionsParams struct {
	TargetUserID string `json:"target_user_id,omitempty" jsonschema:"description=按用户 ID 过滤会话，留空返回全部"`
}

// ListSessionsTool 列出活跃会话（仅管理员，通过 toolsDB 直接查询）
func ListSessionsTool(ctx context.Context, p ListSessionsParams) (string, error) {
	if toolsDB == nil {
		return "", fmt.Errorf("数据库未初始化")
	}

	var query string
	var args []any
	if p.TargetUserID != "" {
		query = "SELECT id, user_id, created_at, expires_at FROM sessions WHERE user_id = ? ORDER BY created_at DESC"
		args = append(args, p.TargetUserID)
	} else {
		query = "SELECT id, user_id, created_at, expires_at FROM sessions ORDER BY created_at DESC"
	}

	rows, err := toolsDB.QueryContext(ctx, query, args...)
	if err != nil {
		return "", fmt.Errorf("查询会话失败: %w", err)
	}
	defer rows.Close()

	type sessionInfo struct {
		ID        string `json:"id"`
		UserID    string `json:"user_id"`
		CreatedAt string `json:"created_at"`
		ExpiresAt string `json:"expires_at"`
	}
	var sessions []sessionInfo
	for rows.Next() {
		var s sessionInfo
		var createdAt, expiresAt int64
		if err := rows.Scan(&s.ID, &s.UserID, &createdAt, &expiresAt); err != nil {
			return "", fmt.Errorf("读取会话失败: %w", err)
		}
		s.CreatedAt = formatTime(createdAt)
		s.ExpiresAt = formatTime(expiresAt)
		sessions = append(sessions, s)
	}
	if len(sessions) == 0 {
		return "暂无活跃会话", nil
	}

	data, err := json.MarshalIndent(sessions, "", "  ")
	if err != nil {
		return "", fmt.Errorf("格式化会话列表失败: %w", err)
	}
	return string(data), nil
}

// DeleteSessionParams 终止会话参数（仅管理员可用）
type DeleteSessionParams struct {
	SessionID string `json:"session_id" jsonschema:"description=要终止的会话 ID"`
}

// DeleteSessionTool 终止指定会话/强制登出（仅管理员）
// 防止管理员终止自己的当前会话
func DeleteSessionTool(ctx context.Context, p DeleteSessionParams) (string, error) {
	if sessionStore == nil {
		return "", fmt.Errorf("会话存储未初始化")
	}
	if p.SessionID == "" {
		return "", fmt.Errorf("会话 ID 不能为空")
	}

	// 防止管理员终止自己的当前会话（会导致自己立即登出）
	ac := auth.GetAuthContext(ctx)
	if ac != nil && ac.SessionID == p.SessionID {
		return "", fmt.Errorf("不能终止自己的当前会话")
	}

	if err := sessionStore.Delete(ctx, p.SessionID); err != nil {
		return "", fmt.Errorf("终止会话失败: %w", err)
	}
	return fmt.Sprintf("会话 %s 已终止（用户已被强制登出）", p.SessionID), nil
}
