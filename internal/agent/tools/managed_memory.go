package tools

import (
	"context"
	"fmt"
	"strings"

	"basic_agent/internal/auth"
	"basic_agent/internal/memory"
)

var managedMemoryService *memory.Service

func SetMemoryService(service *memory.Service) {
	managedMemoryService = service
}

func managedMemoryScope(ctx context.Context, userID string) memory.Scope {
	tenantID := "default"
	if authContext := auth.GetAuthContext(ctx); authContext != nil &&
		strings.TrimSpace(authContext.TenantID) != "" {
		tenantID = authContext.TenantID
	}
	return memory.Scope{
		TenantID: tenantID,
		UserID:   userID,
		Scope:    memory.ScopeUser,
	}
}

func managedMemoryKey(category string, key string) (string, memory.MemoryType, error) {
	category = strings.ToLower(strings.TrimSpace(category))
	key = strings.TrimSpace(key)
	if key == "" {
		return "", "", fmt.Errorf("记忆标识不能为空")
	}
	switch category {
	case "preference":
		return "preference:" + key, memory.TypeUserPreference, nil
	case "habit":
		return "habit:" + key, memory.TypeUserPreference, nil
	case "fact":
		return "fact:" + key, memory.TypeVerifiedFact, nil
	case "history":
		return "history:" + key, memory.TypeVerifiedFact, nil
	default:
		return "", "", fmt.Errorf(
			"不支持的记忆类别 %q，可选：preference、fact、habit、history", category,
		)
	}
}

func listManagedMemories(ctx context.Context, userID string) ([]memory.Memory, error) {
	if managedMemoryService == nil {
		return nil, fmt.Errorf("长期记忆服务未初始化")
	}
	return managedMemoryService.List(ctx, memory.MemoryListQuery{
		Scope:  managedMemoryScope(ctx, userID),
		Status: memory.StatusActive,
		Limit:  1000,
	})
}

func managedMemoryCategory(item memory.Memory) string {
	if category, _, found := strings.Cut(item.Key, ":"); found {
		switch category {
		case "preference", "fact", "habit", "history":
			return category
		}
	}
	switch item.Type {
	case memory.TypeUserPreference:
		return "preference"
	default:
		return "fact"
	}
}

func managedMemoryDisplayKey(item memory.Memory) string {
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
