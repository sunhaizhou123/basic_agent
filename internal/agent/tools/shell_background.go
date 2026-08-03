package tools

import (
	"context"
	"fmt"
)

// TaskOutputParams 后台任务输出参数
type TaskOutputParams struct {
	TaskID string `json:"task_id" jsonschema:"description=后台任务 ID"`
}

// TaskStopParams 停止后台任务参数
type TaskStopParams struct {
	TaskID string `json:"task_id" jsonschema:"description=要停止的后台任务 ID"`
}

// TaskOutputTool 获取后台任务输出
func (d *ToolDeps) TaskOutputTool(ctx context.Context, p TaskOutputParams) (string, error) {
	if d.BackgroundMgr == nil {
		return "后台任务管理器未初始化", nil
	}
	t, ok := d.BackgroundMgr.Get(p.TaskID)
	if !ok {
		return fmt.Sprintf("后台任务 %s 不存在", p.TaskID), nil
	}
	if !isAdminFromCtx(ctx) && (getUserIDFromCtx(ctx) == "" || t.UserID != getUserIDFromCtx(ctx)) {
		return "无权访问该后台任务", nil
	}
	return fmt.Sprintf("状态: %s\n输出:\n%s", t.Status, t.Output), nil
}

// TaskStopTool 停止后台任务
func (d *ToolDeps) TaskStopTool(ctx context.Context, p TaskStopParams) (string, error) {
	if d.BackgroundMgr == nil {
		return "后台任务管理器未初始化", nil
	}
	task, ok := d.BackgroundMgr.Get(p.TaskID)
	if !ok {
		return fmt.Sprintf("后台任务 %s 不存在", p.TaskID), nil
	}
	if !isAdminFromCtx(ctx) && (getUserIDFromCtx(ctx) == "" || task.UserID != getUserIDFromCtx(ctx)) {
		return "无权停止该后台任务", nil
	}
	if err := d.BackgroundMgr.Stop(p.TaskID); err != nil {
		return fmt.Sprintf("停止后台任务失败: %s", err.Error()), nil
	}
	return fmt.Sprintf("后台任务 %s 已停止", p.TaskID), nil
}
