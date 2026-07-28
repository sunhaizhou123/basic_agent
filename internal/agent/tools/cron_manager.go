package tools

import (
	"context"
	"fmt"

	"basic_agent/internal/cron"
)

// CronCreateParams 创建定时任务参数
type CronCreateParams struct {
	Cron      string `json:"cron" jsonschema:"description=5字段 cron 表达式（本地时区）"`
	Prompt    string `json:"prompt" jsonschema:"description=触发时执行的提示"`
	Recurring bool   `json:"recurring" jsonschema:"description=是否重复执行"`
}

// CronDeleteParams 删除定时任务参数
type CronDeleteParams struct {
	ID string `json:"id" jsonschema:"description=要删除的 cron 任务 ID"`
}

// CronListParams 列出定时任务参数
type CronListParams struct{}

// cronScheduler 全局调度器（由 main.go 通过 SetCronScheduler 注入）
var cronScheduler cron.Scheduler

// SetCronScheduler 设置定时任务调度器
func SetCronScheduler(s cron.Scheduler) {
	cronScheduler = s
}

// CronCreateTool 创建定时任务
func CronCreateTool(ctx context.Context, p CronCreateParams) (string, error) {
	if cronScheduler == nil {
		return "定时任务调度器未初始化", nil
	}
	job := &cron.Job{
		Cron:      p.Cron,
		Prompt:    p.Prompt,
		Recurring: p.Recurring,
		UserID:    getUserIDFromCtx(ctx),
	}
	id, err := cronScheduler.Create(ctx, job)
	if err != nil {
		return fmt.Sprintf("创建定时任务失败: %s", err.Error()), nil
	}
	recur := "一次性"
	if p.Recurring {
		recur = "重复"
	}
	return fmt.Sprintf("定时任务已创建: %s (ID: %s, %s)", p.Cron, id, recur), nil
}

// CronDeleteTool 删除定时任务（验证用户隔离）
func CronDeleteTool(ctx context.Context, p CronDeleteParams) (string, error) {
	if cronScheduler == nil {
		return "定时任务调度器未初始化", nil
	}
	// 先获取任务验证归属
	job, err := cronScheduler.Get(ctx, p.ID)
	if err != nil {
		return fmt.Sprintf("获取定时任务失败: %s", err.Error()), nil
	}
	userID := getUserIDFromCtx(ctx)
	if !isAdminFromCtx(ctx) && job.UserID != userID {
		return "无权删除该定时任务", nil
	}
	if err := cronScheduler.Delete(ctx, p.ID); err != nil {
		return fmt.Sprintf("删除定时任务失败: %s", err.Error()), nil
	}
	return fmt.Sprintf("定时任务 %s 已删除", p.ID), nil
}

// CronListTool 列出当前用户的定时任务
func CronListTool(ctx context.Context, _ CronListParams) (string, error) {
	if cronScheduler == nil {
		return "定时任务调度器未初始化", nil
	}
	userID := getUserIDFromCtx(ctx)
	jobs := cronScheduler.ListByUser(ctx, userID)
	if len(jobs) == 0 {
		return "当前无定时任务", nil
	}
	var result string
	for _, j := range jobs {
		recur := "一次性"
		if j.Recurring {
			recur = "重复"
		}
		result += fmt.Sprintf("ID: %s | Cron: %s | %s | %s\n", j.ID, j.Cron, recur, j.Prompt)
	}
	return result, nil
}
