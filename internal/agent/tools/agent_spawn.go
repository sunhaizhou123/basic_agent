package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"basic_agent/internal/hitl"
)

// AskUserQuestionParams 询问用户参数
type AskUserQuestionParams struct {
	Question string   `json:"question" jsonschema:"description=要问用户的问题"`
	Options  []string `json:"options,omitempty" jsonschema:"description=选项列表 1-4个"`
}

// AskUserQuestionTool 中断执行，等待用户回复
// 使用 HITL 审批机制（InterruptForToolApproval），用户通过审批卡片回复
func AskUserQuestionTool(ctx context.Context, p AskUserQuestionParams) (string, error) {
	// 构建审批展示
	description := p.Question
	if len(p.Options) > 0 {
		description += " 选项: " + strings.Join(p.Options, "、")
	}

	presentation := hitl.ApprovalPresentation{
		Title:   "请回答问题",
		Summary: p.Question,
		Risk:    "Agent 正在等待您的回复才能继续。",
	}
	if len(p.Options) > 0 {
		items := make([]hitl.ApprovalItem, 0, len(p.Options))
		for _, opt := range p.Options {
			items = append(items, hitl.ApprovalItem{
				Action: opt,
			})
		}
		presentation.Items = items
	}

	argsJSON, _ := json.Marshal(p)
	request := hitl.PendingApprovalRequest{
		Description:  description,
		Presentation: presentation,
		ToolName:     "ask_user_question",
		ToolArgs:     string(argsJSON),
	}
	if err := hitl.InterruptForToolApproval(ctx, request); err != nil {
		return fmt.Sprintf("中断等待用户输入失败: %s", err.Error()), nil
	}
	return "用户已回复", nil
}

// EnterPlanModeTool and ExitPlanModeTool removed — approval modes unified to accept_edits

