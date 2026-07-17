package agent

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
)

// SubAgentConfig 子 Agent 配置
type SubAgentConfig struct {
	Name         string
	Description  string
	SystemPrompt string
	Tools        []tool.BaseTool
}

// NewSupervisorAgent 创建 Supervisor 中心路由 Agent
// 每个子 Agent 内部运行 ReAct，supervisor 通过 AgentTool 路由
func NewSupervisorAgent(ctx context.Context, chatModel model.BaseChatModel, subs []SubAgentConfig, maxIter int) (*adk.ChatModelAgent, error) {
	if maxIter <= 0 {
		maxIter = 10
	}

	// 创建子 Agent 并包装为 AgentTool
	var agentTools []tool.BaseTool
	for _, sub := range subs {
		subAgent, err := NewReActAgent(ctx, sub.Name, sub.Description, sub.SystemPrompt, chatModel, sub.Tools, maxIter)
		if err != nil {
			return nil, fmt.Errorf("创建子 Agent %s 失败: %w", sub.Name, err)
		}

		agentTool := adk.NewAgentTool(ctx, subAgent)
		agentTools = append(agentTools, agentTool)
	}

	// 创建 Supervisor Agent
	supervisor, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name:          "supervisor",
		Description:   "中心路由器，根据用户问题分派给合适的子 Agent",
		Instruction:   "你是中心路由器。根据用户问题的性质，将其分派给最合适的子 Agent 处理。你可以看到可用的子 Agent 列表，请选择最合适的一个来处理用户请求，然后汇总结果返回给用户。",
		Model:         chatModel,
		MaxIterations: maxIter,
		ToolsConfig: adk.ToolsConfig{
			ToolsNodeConfig: composeToolsNodeConfig(agentTools),
		},
	})
	if err != nil {
		return nil, fmt.Errorf("创建 Supervisor Agent 失败: %w", err)
	}

	return supervisor, nil
}
