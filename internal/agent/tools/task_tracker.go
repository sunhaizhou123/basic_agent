package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"basic_agent/internal/auth"
	"basic_agent/internal/task"
)

// TaskCreateParams 创建任务参数
type TaskCreateParams struct {
	Subject     string `json:"subject" jsonschema:"description=任务标题"`
	Description string `json:"description" jsonschema:"description=任务描述"`
	ActiveForm  string `json:"active_form,omitempty" jsonschema:"description=进行时显示文本"`
}

// TaskGetParams 获取任务参数
type TaskGetParams struct {
	TaskID string `json:"task_id" jsonschema:"description=任务 ID"`
}

// TaskListParams 列出任务参数
type TaskListParams struct{}

// TaskUpdateParams 更新任务参数
type TaskUpdateParams struct {
	TaskID       string   `json:"task_id" jsonschema:"description=任务 ID"`
	Status       string   `json:"status,omitempty" jsonschema:"description=新状态: pending/in_progress/completed/deleted"`
	Subject      string   `json:"subject,omitempty" jsonschema:"description=新标题"`
	Owner        string   `json:"owner,omitempty" jsonschema:"description=负责人"`
	AddBlockedBy []string `json:"add_blocked_by,omitempty" jsonschema:"description=添加依赖任务 ID"`
	AddBlocks    []string `json:"add_blocks,omitempty" jsonschema:"description=添加被阻塞任务 ID"`
}

// taskStore 全局任务存储（由 main.go 通过 SetTaskStore 注入）
var taskStore task.TaskStore

// SetTaskStore 设置任务存储（由 main.go 初始化时调用）
func SetTaskStore(store task.TaskStore) {
	taskStore = store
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

// taskToMap converts a Task to a map with human-readable timestamps for LLM output.
func taskToMap(t *task.Task) map[string]any {
	m := map[string]any{
		"id":          t.ID,
		"subject":     t.Subject,
		"description": t.Description,
		"status":      t.Status,
		"created_at":  formatTime(t.CreatedAt),
		"updated_at":  formatTime(t.UpdatedAt),
		"user_id":     t.UserID,
	}
	if t.Owner != "" {
		m["owner"] = t.Owner
	}
	if t.ActiveForm != "" {
		m["active_form"] = t.ActiveForm
	}
	if len(t.BlockedBy) > 0 {
		m["blocked_by"] = t.BlockedBy
	}
	if len(t.Blocks) > 0 {
		m["blocks"] = t.Blocks
	}
	return m
}

// TaskCreateTool 创建任务
func TaskCreateTool(ctx context.Context, p TaskCreateParams) (string, error) {
	if taskStore == nil {
		return "任务存储未初始化", nil
	}
	metadata := map[string]any{}
	if executionScope, ok := task.ExecutionScopeFromContext(ctx); ok {
		metadata["thread_id"] = executionScope.ThreadID
		if executionScope.ProjectID != "" {
			metadata["project_id"] = executionScope.ProjectID
		}
		if executionScope.AgentID != "" {
			metadata["agent_id"] = executionScope.AgentID
		}
	}
	t := &task.Task{
		Subject:     p.Subject,
		Description: p.Description,
		ActiveForm:  p.ActiveForm,
		Metadata:    metadata,
		UserID:      getUserIDFromCtx(ctx),
	}
	if err := taskStore.Create(ctx, t); err != nil {
		return fmt.Sprintf("创建任务失败: %s", err.Error()), nil
	}
	return fmt.Sprintf("任务已创建: %s (ID: %s)", t.Subject, t.ID), nil
}

// TaskGetTool 获取任务详情（验证用户隔离）
func TaskGetTool(ctx context.Context, p TaskGetParams) (string, error) {
	if taskStore == nil {
		return "任务存储未初始化", nil
	}
	t, err := taskStore.Get(ctx, p.TaskID)
	if err != nil {
		return fmt.Sprintf("获取任务失败: %s", err.Error()), nil
	}
	// 用户隔离：只有 owner 或 admin 才能查看
	userID := getUserIDFromCtx(ctx)
	if !isAdminFromCtx(ctx) && t.UserID != userID {
		return "无权访问该任务", nil
	}
	data, _ := json.MarshalIndent(taskToMap(t), "", "  ")
	return string(data), nil
}

// TaskListTool 列出所有任务（按用户过滤）
func TaskListTool(ctx context.Context, _ TaskListParams) (string, error) {
	if taskStore == nil {
		return "任务存储未初始化", nil
	}
	tasks := taskStore.List(ctx, getUserIDFromCtx(ctx))
	if len(tasks) == 0 {
		return "当前无任务", nil
	}
	out := make([]map[string]any, len(tasks))
	for i, t := range tasks {
		out[i] = taskToMap(t)
	}
	data, _ := json.MarshalIndent(out, "", "  ")
	return string(data), nil
}

// TaskUpdateTool 更新任务（验证用户隔离）
func TaskUpdateTool(ctx context.Context, p TaskUpdateParams) (string, error) {
	if taskStore == nil {
		return "任务存储未初始化", nil
	}
	t, err := taskStore.Get(ctx, p.TaskID)
	if err != nil {
		return fmt.Sprintf("获取任务失败: %s", err.Error()), nil
	}
	// 用户隔离：只有 owner 或 admin 才能修改
	userID := getUserIDFromCtx(ctx)
	if !isAdminFromCtx(ctx) && t.UserID != userID {
		return "无权修改该任务", nil
	}
	if p.Status != "" {
		t.Status = p.Status
	}
	if p.Subject != "" {
		t.Subject = p.Subject
	}
	if p.Owner != "" {
		t.Owner = p.Owner
	}
	if len(p.AddBlockedBy) > 0 {
		t.BlockedBy = append(t.BlockedBy, p.AddBlockedBy...)
	}
	if len(p.AddBlocks) > 0 {
		t.Blocks = append(t.Blocks, p.AddBlocks...)
	}
	t.UpdatedAt = time.Now().Unix()
	if err := taskStore.Update(ctx, t); err != nil {
		return fmt.Sprintf("更新任务失败: %s", err.Error()), nil
	}
	return fmt.Sprintf("任务 %s 已更新 (状态: %s)", t.ID, t.Status), nil
}
