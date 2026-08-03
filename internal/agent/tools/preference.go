package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"

	domain "basic_agent/internal/memory/domain"
)

type SavePreferenceParams struct {
	Category string `json:"category" jsonschema:"description=偏好类别，例如 preferred_language、preferred_style、preferred_framework"`
	Value    string `json:"value" jsonschema:"description=偏好值，例如 Go、简洁、Gin"`
}

type ListPreferenceParams struct{}

func (d *ToolDeps) SavePreferenceTool(ctx context.Context, params SavePreferenceParams) (string, error) {
	if d.MemoryService == nil {
		return "", fmt.Errorf("长期记忆服务未初始化")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}
	key, memoryType, err := managedMemoryKey("preference", params.Category)
	if err != nil {
		return "", err
	}
	item, err := d.MemoryService.UpsertExplicit(
		ctx, managedMemoryScope(ctx, userID), key, memoryType, params.Value,
	)
	if err != nil {
		return "", fmt.Errorf("保存偏好失败: %w", err)
	}
	return fmt.Sprintf("已记录偏好：%s = %s（记忆 ID：%s）",
		params.Category, params.Value, item.ID,
	), nil
}

func (d *ToolDeps) ListPreferenceTool(ctx context.Context, _ ListPreferenceParams) (string, error) {
	if d.MemoryService == nil {
		return "", fmt.Errorf("长期记忆服务未初始化")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}
	items, err := d.listManagedMemories(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("读取偏好失败: %w", err)
	}
	type preference struct {
		key   string
		value string
	}
	var preferences []preference
	for _, item := range items {
		if item.Type != domain.TypeUserPreference || managedMemoryCategory(item) != "preference" {
			continue
		}
		preferences = append(preferences, preference{
			key: managedMemoryDisplayKey(item), value: item.Content,
		})
	}
	if len(preferences) == 0 {
		return "暂无偏好记录", nil
	}
	sort.Slice(preferences, func(i, j int) bool {
		return preferences[i].key < preferences[j].key
	})
	var builder strings.Builder
	builder.WriteString("当前用户偏好：\n")
	for _, item := range preferences {
		fmt.Fprintf(&builder, "- %s: %s\n", item.key, item.value)
	}
	return strings.TrimSpace(builder.String()), nil
}
