package agent

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
)

// NewReActAgent 创建 ReAct Agent（基于 adk.NewChatModelAgent）
func NewReActAgent(ctx context.Context, name, desc, systemPrompt string, chatModel model.BaseChatModel, tools []tool.BaseTool, maxIter int) (*adk.ChatModelAgent, error) {
	if maxIter <= 0 {
		maxIter = 10
	}

	agent, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name:          name,
		Description:   desc,
		Instruction:   systemPrompt,
		Model:         chatModel,
		MaxIterations: maxIter,
		ToolsConfig: adk.ToolsConfig{
			ToolsNodeConfig: composeToolsNodeConfig(tools),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("创建 ReAct Agent 失败: %w", err)
	}

	return agent, nil
}
