package tools

import (
	"context"
	"fmt"
	"strings"

	"basic_agent/internal/auth"
	domain "basic_agent/internal/memory/domain"
)

func managedMemoryScope(ctx context.Context, userID string) domain.Scope {
	tenantID := "default"
	if authContext := auth.GetAuthContext(ctx); authContext != nil &&
		strings.TrimSpace(authContext.TenantID) != "" {
		tenantID = authContext.TenantID
	}
	return domain.Scope{
		TenantID: tenantID,
		UserID:   userID,
		Scope:    domain.ScopeUser,
	}
}

func managedMemoryKey(category string, key string) (string, domain.MemoryType, error) {
	category = strings.ToLower(strings.TrimSpace(category))
	key = strings.TrimSpace(key)
	if key == "" {
		return "", "", fmt.Errorf("记忆标识不能为空")
	}
	switch category {
	case "preference":
		return "preference:" + key, domain.TypeUserPreference, nil
	case "habit":
		return "habit:" + key, domain.TypeUserPreference, nil
	case "fact":
		return "fact:" + key, domain.TypeVerifiedFact, nil
	case "history":
		return "history:" + key, domain.TypeVerifiedFact, nil
	default:
		return "", "", fmt.Errorf(
			"不支持的记忆类别 %q，可选：preference、fact、habit、history", category,
		)
	}
}

func (d *ToolDeps) listManagedMemories(ctx context.Context, userID string) ([]domain.Memory, error) {
	if d.MemoryService == nil {
		return nil, fmt.Errorf("长期记忆服务未初始化")
	}
	return d.MemoryService.List(ctx, domain.MemoryListQuery{
		Scope:  managedMemoryScope(ctx, userID),
		Status: domain.StatusActive,
		Limit:  1000,
	})
}

func managedMemoryCategory(item domain.Memory) string {
	if category, _, found := strings.Cut(item.Key, ":"); found {
		switch category {
		case "preference", "fact", "habit", "history":
			return category
		}
	}
	switch item.Type {
	case domain.TypeUserPreference:
		return "preference"
	default:
		return "fact"
	}
}

func managedMemoryDisplayKey(item domain.Memory) string {
	if _, key, found := strings.Cut(item.Key, ":"); found && key != "" {
		return key
	}
	if item.Key != "" {
		return item.Key
	}
	if item.Summary != "" && item.Summary != item.Content {
		return item.Summary
	}
	if len(item.ID) > 8 {
		return item.ID[:8]
	}
	return item.ID
}
