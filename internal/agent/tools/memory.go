package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"

	domain "basic_agent/internal/memory/domain"
)

type SaveMemoryParams struct {
	Category string `json:"category" jsonschema:"description=记忆类别：fact（事实）、habit（习惯）、history（历史）"`
	Key      string `json:"key" jsonschema:"description=记忆标识（英文），例如 project、work_hours、visited_paris"`
	Value    string `json:"value" jsonschema:"description=要保存的完整记忆内容"`
}

type RecallMemoryParams struct {
	Category string `json:"category,omitempty" jsonschema:"description=按类别筛选：fact、habit、history、preference 或 all"`
	Query    string `json:"query,omitempty" jsonschema:"description=按记忆键或内容进行关键词搜索"`
}

func (d *ToolDeps) SaveMemoryTool(ctx context.Context, params SaveMemoryParams) (string, error) {
	if d.MemoryService == nil {
		return "", fmt.Errorf("长期记忆服务未初始化")
	}
	category := strings.TrimSpace(params.Category)
	if category != "fact" && category != "habit" && category != "history" {
		return "", fmt.Errorf("不支持的记忆类别 %q，可选：fact、habit、history", category)
	}
	key, memoryType, err := managedMemoryKey(category, params.Key)
	if err != nil {
		return "", err
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}
	item, err := d.MemoryService.UpsertExplicit(
		ctx, managedMemoryScope(ctx, userID), key, memoryType, params.Value,
	)
	if err != nil {
		return "", fmt.Errorf("保存记忆失败: %w", err)
	}
	return fmt.Sprintf("已保存%s：%s = %s（记忆 ID：%s）",
		memoryCategoryLabel(category), params.Key, params.Value, item.ID,
	), nil
}

func (d *ToolDeps) RecallMemoryTool(ctx context.Context, params RecallMemoryParams) (string, error) {
	if d.MemoryService == nil {
		return "", fmt.Errorf("长期记忆服务未初始化")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}
	items, err := d.listManagedMemories(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("检索记忆失败: %w", err)
	}
	return filterAndFormatManagedMemories(items, params.Category, params.Query), nil
}

func filterAndFormatManagedMemories(
	items []domain.Memory,
	category string,
	query string,
) string {
	category = strings.ToLower(strings.TrimSpace(category))
	query = strings.ToLower(strings.TrimSpace(query))
	type entry struct {
		category string
		key      string
		content  string
	}
	var entries []entry
	for _, item := range items {
		itemCategory := managedMemoryCategory(item)
		if category != "" && category != "all" && category != itemCategory {
			continue
		}
		key := managedMemoryDisplayKey(item)
		if query != "" && !strings.Contains(strings.ToLower(key+" "+item.Content), query) {
			continue
		}
		entries = append(entries, entry{
			category: itemCategory,
			key:      key,
			content:  item.Content,
		})
	}
	if len(entries) == 0 {
		if query != "" {
			return fmt.Sprintf("未找到与 %q 相关的记忆", query)
		}
		return "暂无记忆记录"
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].category == entries[j].category {
			return entries[i].key < entries[j].key
		}
		return entries[i].category < entries[j].category
	})
	var builder strings.Builder
	currentCategory := ""
	for _, item := range entries {
		if item.category != currentCategory {
			if builder.Len() > 0 {
				builder.WriteByte('\n')
			}
			currentCategory = item.category
			fmt.Fprintf(&builder, "【%s】\n", memoryCategoryLabel(currentCategory))
		}
		fmt.Fprintf(&builder, "- %s: %s\n", item.key, item.content)
	}
	return strings.TrimSpace(builder.String())
}

func memoryCategoryLabel(category string) string {
	switch category {
	case "preference":
		return "偏好"
	case "habit":
		return "习惯"
	case "history":
		return "历史"
	case "fact":
		return "事实"
	default:
		return "记忆"
	}
}
