package tools

import (
	"context"
	"errors"
	"fmt"
	"strings"

	domain "basic_agent/internal/memory/domain"
	"basic_agent/internal/memory/repository"
)

type AdminRecallMemoryParams struct {
	TargetUserID string `json:"target_user_id" jsonschema:"description=目标用户 ID"`
	Category     string `json:"category,omitempty" jsonschema:"description=按类别筛选：fact、habit、history、preference 或 all"`
	Query        string `json:"query,omitempty" jsonschema:"description=按记忆键或内容进行关键词搜索"`
}

func (d *ToolDeps) AdminRecallMemoryTool(ctx context.Context, params AdminRecallMemoryParams) (string, error) {
	if d.MemoryService == nil {
		return "", fmt.Errorf("长期记忆服务未初始化")
	}
	if strings.TrimSpace(params.TargetUserID) == "" {
		return "", fmt.Errorf("目标用户 ID 不能为空")
	}
	items, err := d.listManagedMemories(ctx, params.TargetUserID)
	if err != nil {
		return "", fmt.Errorf("检索目标用户记忆失败: %w", err)
	}
	return filterAndFormatManagedMemories(items, params.Category, params.Query), nil
}

type AdminSaveMemoryParams struct {
	TargetUserID string `json:"target_user_id" jsonschema:"description=目标用户 ID"`
	Category     string `json:"category" jsonschema:"description=记忆类别：preference、fact、habit、history"`
	Key          string `json:"key" jsonschema:"description=记忆标识"`
	Value        string `json:"value" jsonschema:"description=记忆内容"`
}

func (d *ToolDeps) AdminSaveMemoryTool(ctx context.Context, params AdminSaveMemoryParams) (string, error) {
	if d.MemoryService == nil {
		return "", fmt.Errorf("长期记忆服务未初始化")
	}
	if strings.TrimSpace(params.TargetUserID) == "" {
		return "", fmt.Errorf("目标用户 ID 不能为空")
	}
	key, memoryType, err := managedMemoryKey(params.Category, params.Key)
	if err != nil {
		return "", err
	}
	item, err := d.MemoryService.UpsertExplicit(
		ctx, managedMemoryScope(ctx, params.TargetUserID), key, memoryType, params.Value,
	)
	if err != nil {
		return "", fmt.Errorf("保存目标用户记忆失败: %w", err)
	}
	return fmt.Sprintf("已保存用户 %s 的记忆：%s = %s（记忆 ID：%s）",
		params.TargetUserID, key, params.Value, item.ID,
	), nil
}

type DeleteMemoryParams struct {
	TargetUserID string `json:"target_user_id,omitempty" jsonschema:"description=目标用户 ID；留空表示当前用户"`
	Key          string `json:"key" jsonschema:"description=要删除的记忆键或记忆 ID"`
}

func (d *ToolDeps) DeleteMemoryTool(ctx context.Context, params DeleteMemoryParams) (string, error) {
	if d.MemoryService == nil {
		return "", fmt.Errorf("长期记忆服务未初始化")
	}
	currentUserID := getUserIDFromCtx(ctx)
	targetUserID := strings.TrimSpace(params.TargetUserID)
	if targetUserID == "" {
		targetUserID = currentUserID
	}
	// 跨用户删除必须由管理员执行，否则构成越权删除他人记忆
	if targetUserID != currentUserID && !isAdminFromCtx(ctx) {
		return "", fmt.Errorf("无权删除其他用户的记忆")
	}
	if targetUserID == "" || strings.TrimSpace(params.Key) == "" {
		return "", fmt.Errorf("目标用户和记忆键不能为空")
	}
	items, err := d.listManagedMemories(ctx, targetUserID)
	if err != nil {
		return "", fmt.Errorf("读取目标用户记忆失败: %w", err)
	}
	var target *domain.Memory
	for index := range items {
		if items[index].ID == params.Key || items[index].Key == params.Key {
			target = &items[index]
			break
		}
	}
	if target == nil {
		return fmt.Sprintf("记忆 %q 不存在", params.Key), nil
	}
	err = d.MemoryService.Delete(
		ctx, managedMemoryScope(ctx, targetUserID), target.ID,
	)
	if errors.Is(err, repository.ErrMemoryNotFound) {
		return fmt.Sprintf("记忆 %q 不存在", params.Key), nil
	}
	if err != nil {
		return "", fmt.Errorf("删除记忆失败: %w", err)
	}
	return fmt.Sprintf("已删除记忆：%s", params.Key), nil
}
