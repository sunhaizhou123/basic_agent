package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"basic_agent/internal/memory"
)

// checkpointStore 全局检查点存储（由 main.go 通过 SetCheckpointStore 注入）
var checkpointStore memory.CheckpointStore

// SetCheckpointStore 设置检查点存储（由 main.go 初始化时调用）
func SetCheckpointStore(store memory.CheckpointStore) {
	checkpointStore = store
}

// ListThreadsParams 列出对话线程参数
type ListThreadsParams struct {
	TargetUserID string `json:"target_user_id,omitempty" jsonschema:"description=查看指定用户的线程（仅管理员可用），留空查看自己的"`
}

// ListThreadsTool 列出对话线程
// admin 可通过 target_user_id 查看其他用户的线程，visitor 只能看自己的
func ListThreadsTool(ctx context.Context, p ListThreadsParams) (string, error) {
	if toolsDB == nil {
		return "", fmt.Errorf("数据库未初始化")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}

	// 确定目标用户
	targetUserID := userID
	if p.TargetUserID != "" {
		if !isAdminFromCtx(ctx) {
			return "", fmt.Errorf("只有管理员可以查看其他用户的线程")
		}
		targetUserID = p.TargetUserID
	}

	rows, err := toolsDB.QueryContext(ctx,
		"SELECT id, title, pinned, created_at, updated_at FROM threads WHERE user_id = ? ORDER BY pinned DESC, updated_at DESC",
		targetUserID,
	)
	if err != nil {
		return "", fmt.Errorf("查询线程失败: %w", err)
	}
	defer rows.Close()

	type threadInfo struct {
		ID        string `json:"id"`
		Title     string `json:"title"`
		Pinned    bool   `json:"pinned"`
		CreatedAt string `json:"created_at"`
		UpdatedAt string `json:"updated_at"`
	}
	var threads []threadInfo
	for rows.Next() {
		var t threadInfo
		var pinned int
		var createdAt, updatedAt int64
		if err := rows.Scan(&t.ID, &t.Title, &pinned, &createdAt, &updatedAt); err != nil {
			return "", fmt.Errorf("读取线程失败: %w", err)
		}
		t.Pinned = pinned == 1
		t.CreatedAt = formatTime(createdAt)
		t.UpdatedAt = formatTime(updatedAt)
		threads = append(threads, t)
	}
	if len(threads) == 0 {
		return fmt.Sprintf("用户 %s 暂无对话线程", targetUserID), nil
	}

	data, err := json.MarshalIndent(threads, "", "  ")
	if err != nil {
		return "", fmt.Errorf("格式化线程列表失败: %w", err)
	}
	return string(data), nil
}

// GetThreadHistoryParams 查看对话消息参数
type GetThreadHistoryParams struct {
	ThreadID     string `json:"thread_id" jsonschema:"description=线程 ID"`
	TargetUserID string `json:"target_user_id,omitempty" jsonschema:"description=目标用户 ID（仅管理员可用，查看其他用户的对话）"`
}

// GetThreadHistoryTool 查看对话消息记录
// admin 可通过 target_user_id 查看其他用户的对话，visitor 只能看自己的
func GetThreadHistoryTool(ctx context.Context, p GetThreadHistoryParams) (string, error) {
	if checkpointStore == nil {
		return "", fmt.Errorf("检查点存储未初始化")
	}
	if p.ThreadID == "" {
		return "", fmt.Errorf("线程 ID 不能为空")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}

	targetUserID := userID
	if p.TargetUserID != "" {
		if !isAdminFromCtx(ctx) {
			return "", fmt.Errorf("只有管理员可以查看其他用户的对话")
		}
		targetUserID = p.TargetUserID
	}

	cp, err := checkpointStore.Load(ctx, targetUserID, p.ThreadID)
	if err != nil {
		return "", fmt.Errorf("加载对话失败: %w", err)
	}
	if cp == nil || len(cp.Messages) == 0 {
		return fmt.Sprintf("线程 %s 暂无消息", p.ThreadID), nil
	}

	var sb strings.Builder
	for _, msg := range cp.Messages {
		role := string(msg.Role)
		content := msg.Content
		fmt.Fprintf(&sb, "[%s] %s\n", role, content)
	}
	return sb.String(), nil
}

// DeleteThreadParams 删除对话线程参数
type DeleteThreadParams struct {
	ThreadID     string `json:"thread_id,omitempty" jsonschema:"description=要删除的线程 ID；若留空且提供 target_user_id（管理员），则删除该用户全部线程"`
	TargetUserID string `json:"target_user_id,omitempty" jsonschema:"description=目标用户 ID（仅管理员可用，删除其他用户的线程）"`
}

// DeleteThreadTool 删除对话线程
// 支持两种模式：
// 1. 指定 thread_id：删除单个线程（校验归属）
// 2. admin 指定 target_user_id 但不指定 thread_id：删除该用户全部线程
func DeleteThreadTool(ctx context.Context, p DeleteThreadParams) (string, error) {
	if toolsDB == nil {
		return "", fmt.Errorf("数据库未初始化")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}

	// 模式 2：admin + target_user_id 无 thread_id = 删除该用户全部线程
	if p.ThreadID == "" && p.TargetUserID != "" {
		if !isAdminFromCtx(ctx) {
			return "", fmt.Errorf("只有管理员可以删除其他用户的线程")
		}

		// 先查出所有线程 ID，逐个调用 checkpointStore.Delete 确保一致性
		rows, err := toolsDB.QueryContext(ctx,
			"SELECT id FROM threads WHERE user_id = ?", p.TargetUserID,
		)
		if err != nil {
			return "", fmt.Errorf("查询线程失败: %w", err)
		}
		var threadIDs []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return "", fmt.Errorf("读取线程 ID 失败: %w", err)
			}
			threadIDs = append(threadIDs, id)
		}
		rows.Close()

		// 逐个删除 checkpoint（best-effort，确保内存中无孤儿数据）
		if checkpointStore != nil {
			for _, tid := range threadIDs {
				_ = checkpointStore.Delete(ctx, p.TargetUserID, tid)
			}
		}

		// 批量删除线程行
		result, err := toolsDB.ExecContext(ctx,
			"DELETE FROM threads WHERE user_id = ?", p.TargetUserID,
		)
		if err != nil {
			return "", fmt.Errorf("删除线程失败: %w", err)
		}
		n, _ := result.RowsAffected()

		return fmt.Sprintf("已删除用户 %s 的全部 %d 个对话线程", p.TargetUserID, n), nil
	}

	// 必须有 thread_id
	if p.ThreadID == "" {
		return "", fmt.Errorf("必须指定 thread_id 或 target_user_id")
	}

	// 模式 1：指定 thread_id，删除单个线程
	targetUserID := userID
	if p.TargetUserID != "" {
		if !isAdminFromCtx(ctx) {
			return "", fmt.Errorf("只有管理员可以删除其他用户的线程")
		}
		targetUserID = p.TargetUserID
	}

	// 校验线程归属
	var ownerCheck string
	err := toolsDB.QueryRowContext(ctx,
		"SELECT user_id FROM threads WHERE id = ?", p.ThreadID,
	).Scan(&ownerCheck)
	if err != nil {
		// 线程不存在
		return fmt.Sprintf("线程 %s 不存在", p.ThreadID), nil
	}
	if ownerCheck != targetUserID {
		return "", fmt.Errorf("线程 %s 不属于目标用户 %s", p.ThreadID, targetUserID)
	}

	// 删除 checkpoint（先删内存中副本）
	if checkpointStore != nil {
		_ = checkpointStore.Delete(ctx, targetUserID, p.ThreadID)
	}

	// 删除线程行（含 checkpoint_json）
	result, err := toolsDB.ExecContext(ctx,
		"DELETE FROM threads WHERE id = ? AND user_id = ?",
		p.ThreadID, targetUserID,
	)
	if err != nil {
		return "", fmt.Errorf("删除线程失败: %w", err)
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return fmt.Sprintf("线程 %s 不存在或不属于目标用户", p.ThreadID), nil
	}

	return fmt.Sprintf("线程 %s 已删除", p.ThreadID), nil
}
