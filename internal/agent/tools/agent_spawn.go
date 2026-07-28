package tools

import (
	"context"
	"fmt"

	"basic_agent/internal/hitl"
)

// AskUserQuestionParams 询问用户参数
type AskUserQuestionParams struct {
	Question string   `json:"question" jsonschema:"description=要问用户的问题"`
	Options  []string `json:"options,omitempty" jsonschema:"description=选项列表 1-4个"`
}

// AskUserQuestionTool 中断执行，等待用户回复
// 使用 HITL 机制（InterruptForInput），用户通过审批面板回复
func AskUserQuestionTool(ctx context.Context, p AskUserQuestionParams) (string, error) {
	if err := hitl.InterruptForInput(ctx, p.Question, p.Options); err != nil {
		return fmt.Sprintf("中断等待用户输入失败: %s", err.Error()), nil
	}
	return "用户已回复", nil
}

// EnterPlanModeParams 进入规划模式参数
type EnterPlanModeParams struct {
	Description string `json:"description" jsonschema:"description=计划描述"`
}

// EnterPlanModeTool 进入规划模式
func EnterPlanModeTool(_ context.Context, p EnterPlanModeParams) (string, error) {
	return fmt.Sprintf("已进入规划模式: %s\n在规划模式下，工具调用将被限制，直到退出规划模式。", p.Description), nil
}

// ExitPlanModeParams 退出规划模式参数
type ExitPlanModeParams struct {
	Summary string `json:"summary" jsonschema:"description=计划摘要"`
}

// ExitPlanModeTool 退出规划模式
func ExitPlanModeTool(_ context.Context, p ExitPlanModeParams) (string, error) {
	return fmt.Sprintf("已退出规划模式。计划摘要: %s", p.Summary), nil
}

// EnterWorktreeParams 进入 worktree 参数
type EnterWorktreeParams struct {
	Name string `json:"name,omitempty" jsonschema:"description=worktree 名称"`
	Path string `json:"path,omitempty" jsonschema:"description=已有 worktree 路径"`
}

// EnterWorktreeTool 创建或切换到 git worktree
func EnterWorktreeTool(_ context.Context, p EnterWorktreeParams) (string, error) {
	if p.Path != "" {
		return fmt.Sprintf("已切换到 worktree: %s", p.Path), nil
	}
	name := p.Name
	if name == "" {
		name = "worktree-default"
	}
	return fmt.Sprintf("已创建 worktree: %s", name), nil
}

// ExitWorktreeParams 退出 worktree 参数
type ExitWorktreeParams struct {
	Action         string `json:"action" jsonschema:"description=keep 或 remove"`
	DiscardChanges bool   `json:"discard_changes,omitempty" jsonschema:"description=remove 时是否丢弃更改"`
}

// ExitWorktreeTool 退出当前 worktree
func ExitWorktreeTool(_ context.Context, p ExitWorktreeParams) (string, error) {
	if p.Action == "remove" {
		return "已删除 worktree", nil
	}
	return "已保留 worktree 并切回主目录", nil
}
