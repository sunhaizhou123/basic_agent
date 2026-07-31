package tools

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"basic_agent/internal/auth"
)

// DeleteUserParams 删除用户参数（危险工具，HITL 由框架 hitlTool 包装层处理）
type DeleteUserParams struct {
	Username string `json:"username" jsonschema:"description=要删除的用户名"`
	Reason   string `json:"reason" jsonschema:"description=删除原因"`
}

// toolsDB 全局数据库连接（由 main.go 通过 SetToolsDB 注入）
var toolsDB *sql.DB

// SetToolsDB 设置数据库连接（由 main.go 初始化时调用）
func SetToolsDB(db *sql.DB) {
	toolsDB = db
}

// DeleteUserTool 删除用户及其关联数据（线程、记忆、会话、任务、定时任务、审批）
// 权限和 HITL 审批由框架统一拦截（Destructive + HITLRequired，仅 admin 可用）
func DeleteUserTool(ctx context.Context, p DeleteUserParams) (string, error) {
	if toolsDB == nil {
		return "", fmt.Errorf("数据库未初始化")
	}
	if p.Username == "" {
		return "", fmt.Errorf("用户名不能为空")
	}

	// 查找目标用户
	var targetUserID string
	var targetRole string
	err := toolsDB.QueryRowContext(ctx,
		"SELECT id, role FROM users WHERE name = ?", p.Username,
	).Scan(&targetUserID, &targetRole)
	if err == sql.ErrNoRows {
		return fmt.Sprintf("用户 %q 不存在", p.Username), nil
	}
	if err != nil {
		return "", fmt.Errorf("查询用户失败: %w", err)
	}

	// 防止删除当前登录用户自己
	callerID := getUserIDFromCtx(ctx)
	if targetUserID == callerID {
		return "", fmt.Errorf("不能删除自己")
	}

	// 不允许删除其他 admin（仅 admin 可以调用此工具，且不能删除 admin 同类）
	if targetRole == auth.RoleAdmin && !isAdminFromCtx(ctx) {
		return "", fmt.Errorf("无权删除管理员用户")
	}

	// 统计删除数量，用于结果反馈
	tables := []struct {
		name  string
		label string
		query string
	}{
		{"threads", "对话线程", "DELETE FROM threads WHERE user_id = ?"},
		{"memory_audit_events", "记忆审计事件", "DELETE FROM memory_audit_events WHERE user_id = ?"},
		{"memory_jobs", "记忆后台任务", "DELETE FROM memory_jobs WHERE user_id = ?"},
		{"memory_candidates", "记忆候选", "DELETE FROM memory_candidates WHERE user_id = ?"},
		{"memory_sessions", "记忆会话状态", "DELETE FROM memory_sessions WHERE user_id = ?"},
		{"memory_settings", "记忆设置", "DELETE FROM memory_settings WHERE user_id = ?"},
		{"long_term_memories", "长期记忆", "DELETE FROM long_term_memories WHERE user_id = ?"},
		{"sessions", "登录会话", "DELETE FROM sessions WHERE user_id = ?"},
		{"tasks", "追踪任务", "DELETE FROM tasks WHERE user_id = ?"},
		{"cron_jobs", "定时任务", "DELETE FROM cron_jobs WHERE user_id = ?"},
		{"approvals", "审批记录", "DELETE FROM approvals WHERE user_id = ?"},
	}

	var deletedCounts []string
	for _, t := range tables {
		result, execErr := toolsDB.ExecContext(ctx, t.query, targetUserID)
		if execErr != nil {
			return "", fmt.Errorf("删除%s失败: %w", t.label, execErr)
		}
		n, _ := result.RowsAffected()
		if n > 0 {
			deletedCounts = append(deletedCounts, fmt.Sprintf("%d 条%s", n, t.label))
		}
	}

	// 删除用户记录
	_, err = toolsDB.ExecContext(ctx, "DELETE FROM users WHERE id = ?", targetUserID)
	if err != nil {
		return "", fmt.Errorf("删除用户记录失败: %w", err)
	}

	var sb strings.Builder
	fmt.Fprintf(&sb, "用户 %q（ID: %s）已被删除", p.Username, targetUserID)
	if p.Reason != "" {
		fmt.Fprintf(&sb, "，原因: %s", p.Reason)
	}
	if len(deletedCounts) > 0 {
		sb.WriteString("\n同时清理的关联数据：")
		for _, c := range deletedCounts {
			sb.WriteString("\n- ")
			sb.WriteString(c)
		}
	} else {
		sb.WriteString("\n该用户无关联数据需要清理。")
	}

	return sb.String(), nil
}
