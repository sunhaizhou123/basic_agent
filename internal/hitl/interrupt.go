package hitl

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/compose"
)

// InterruptForApproval 在危险工具调用前中断，等待人工审批
// 中断后 Agent 挂起，Web 页面展示审批 payload，人批准/拒绝后通过 Runner.Resume 恢复
func InterruptForApproval(ctx context.Context, toolName, toolArgs string) error {
	return compose.Interrupt(ctx, map[string]any{
		"question":  fmt.Sprintf("是否确认执行工具 %s？参数: %s", toolName, toolArgs),
		"tool_name": toolName,
		"tool_args": toolArgs,
	})
}
