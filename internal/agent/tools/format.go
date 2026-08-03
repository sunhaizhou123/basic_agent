package tools

import (
	"context"
	"time"

	"basic_agent/internal/auth"
)

// formatTime converts a Unix timestamp (seconds) to a human-readable string.
// Returns "" for zero values.
func formatTime(unix int64) string {
	if unix == 0 {
		return ""
	}
	return time.Unix(unix, 0).Format("2006-01-02 15:04:05")
}

// maskIdentifier hides sensitive identifiers (session IDs, tokens) so they
// never enter model messages or ToolResult content. Only a short prefix is
// retained to help the human operator distinguish entries.
func maskIdentifier(value string) string {
	runes := []rune(value)
	if len(runes) <= 8 {
		return "已隐藏"
	}
	return string(runes[:4]) + "****（已隐藏）"
}

// getUserIDFromCtx 从 context 获取用户 ID
func getUserIDFromCtx(ctx context.Context) string {
	if ac := auth.GetAuthContext(ctx); ac != nil {
		return ac.UserID
	}
	return ""
}

// isAdminFromCtx 从 context 检查是否为 admin
func isAdminFromCtx(ctx context.Context) bool {
	if ac := auth.GetAuthContext(ctx); ac != nil {
		return ac.Role == "admin"
	}
	return false
}

