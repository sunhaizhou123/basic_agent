package tools

import (
	"context"
	"fmt"
)

// AdminRecallMemoryParams 管理员查看任意用户记忆参数
type AdminRecallMemoryParams struct {
	TargetUserID string `json:"target_user_id" jsonschema:"description=目标用户 ID"`
	Category     string `json:"category,omitempty" jsonschema:"description=按类别筛选：fact, habit, history, preference, 或 all（留空返回全部）"`
	Query        string `json:"query,omitempty" jsonschema:"description=搜索关键词（模糊匹配记忆键或值），留空返回该类别全部"`
}

// AdminRecallMemoryTool 查看任意用户的长期记忆（仅管理员）
// 与 RecallMemoryTool 共享过滤逻辑，但可指定目标用户
func AdminRecallMemoryTool(ctx context.Context, p AdminRecallMemoryParams) (string, error) {
	if prefMemoryStore == nil {
		return "", fmt.Errorf("记忆存储未初始化")
	}
	if !isAdminFromCtx(ctx) {
		return "", fmt.Errorf("只有管理员可以查看其他用户的记忆")
	}
	if p.TargetUserID == "" {
		return "", fmt.Errorf("目标用户 ID 不能为空")
	}

	allMemories, err := prefMemoryStore.List(ctx, p.TargetUserID)
	if err != nil {
		return "", fmt.Errorf("检索记忆失败: %w", err)
	}
	if len(allMemories) == 0 {
		return fmt.Sprintf("用户 %s 暂无记忆记录", p.TargetUserID), nil
	}

	result := filterAndFormatMemories(allMemories, p.Category, p.Query)
	return fmt.Sprintf("用户 %s 的记忆：\n%s", p.TargetUserID, result), nil
}

// AdminSaveMemoryParams 管理员写入任意用户记忆参数
type AdminSaveMemoryParams struct {
	TargetUserID string `json:"target_user_id" jsonschema:"description=目标用户 ID"`
	Category     string `json:"category" jsonschema:"description=记忆类别：fact(事实), habit(习惯), history(历史/背景)"`
	Key          string `json:"key" jsonschema:"description=记忆标识（英文），如 project, work_hours, visited_paris"`
	Value        string `json:"value" jsonschema:"description=记忆内容"`
}

// AdminSaveMemoryTool 写入或修改任意用户的长期记忆（仅管理员）
func AdminSaveMemoryTool(ctx context.Context, p AdminSaveMemoryParams) (string, error) {
	if prefMemoryStore == nil {
		return "", fmt.Errorf("记忆存储未初始化")
	}
	if !isAdminFromCtx(ctx) {
		return "", fmt.Errorf("只有管理员可以修改其他用户的记忆")
	}
	if p.TargetUserID == "" {
		return "", fmt.Errorf("目标用户 ID 不能为空")
	}

	// 校验类别
	if p.Category == "" {
		return "", fmt.Errorf("记忆类别不能为空，可选：fact(事实), habit(习惯), history(历史/背景)")
	}
	if _, ok := allowedCategories[p.Category]; !ok {
		return "", fmt.Errorf("不支持的类别 %q，可选：fact(事实), habit(习惯), history(历史/背景)", p.Category)
	}
	if p.Key == "" {
		return "", fmt.Errorf("记忆标识不能为空")
	}
	if p.Value == "" {
		return "", fmt.Errorf("记忆内容不能为空")
	}

	storageKey := p.Category + ":" + p.Key
	if err := prefMemoryStore.Put(ctx, p.TargetUserID, storageKey, p.Value); err != nil {
		return "", fmt.Errorf("保存记忆失败: %w", err)
	}

	categoryCN := allowedCategories[p.Category]
	return fmt.Sprintf("已为用户 %s 保存%s: %s = %s", p.TargetUserID, categoryCN, p.Key, p.Value), nil
}

// DeleteMemoryParams 删除记忆键参数
type DeleteMemoryParams struct {
	Key          string `json:"key" jsonschema:"description=要删除的记忆键（完整存储键，如 fact:project）"`
	TargetUserID string `json:"target_user_id,omitempty" jsonschema:"description=目标用户 ID（仅管理员可用，删除其他用户的记忆）"`
}

// DeleteMemoryTool 删除一个记忆键
// admin 可通过 target_user_id 删除其他用户的记忆，visitor 只能删自己的
func DeleteMemoryTool(ctx context.Context, p DeleteMemoryParams) (string, error) {
	if prefMemoryStore == nil {
		return "", fmt.Errorf("记忆存储未初始化")
	}
	if p.Key == "" {
		return "", fmt.Errorf("记忆键不能为空")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}

	targetUserID := userID
	if p.TargetUserID != "" {
		if !isAdminFromCtx(ctx) {
			return "", fmt.Errorf("只有管理员可以删除其他用户的记忆")
		}
		targetUserID = p.TargetUserID
	}

	if err := prefMemoryStore.Delete(ctx, targetUserID, p.Key); err != nil {
		return "", fmt.Errorf("删除记忆失败: %w", err)
	}
	return fmt.Sprintf("已删除用户 %s 的记忆: %s", targetUserID, p.Key), nil
}
