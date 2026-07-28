package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// SubAgentConfig 子 Agent 配置
type SubAgentConfig struct {
	Name         string
	Description  string
	SystemPrompt string
	Tools        []tool.BaseTool
	ApprovalMode ApprovalMode // 子 Agent 独立审批模式；空字符串 = 继承请求级别模式
}

// approvalModeTool 在将上下文传递给内部工具前注入指定的 ApprovalMode。
// mode 为空时是透明透传，不增加包装开销。
type approvalModeTool struct {
	inner tool.InvokableTool
	mode  ApprovalMode
}

func (t *approvalModeTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return t.inner.Info(ctx)
}

func (t *approvalModeTool) InvokableRun(ctx context.Context, args string, opts ...tool.Option) (string, error) {
	if t.mode != "" {
		ctx = WithApprovalMode(ctx, t.mode)
	}
	return t.inner.InvokableRun(ctx, args, opts...)
}

// wrapToolsWithApprovalMode 为非空 mode 的每个工具包装上下文注入器。
// mode 为空时直接返回原始工具，让请求级别模式不变地流经。
func wrapToolsWithApprovalMode(tools []tool.BaseTool, mode ApprovalMode) []tool.BaseTool {
	if mode == "" {
		return tools
	}
	wrapped := make([]tool.BaseTool, len(tools))
	for i, t := range tools {
		inv, ok := t.(tool.InvokableTool)
		if !ok {
			// 安全回退：无法断言时保留原始工具
			wrapped[i] = t
			continue
		}
		wrapped[i] = &approvalModeTool{inner: inv, mode: mode}
	}
	return wrapped
}

// SubAgentModes 返回子 Agent 名称到已配置的 ApprovalMode 的映射，
// 供 SSE 事件向前端报告每个子 Agent 的当前模式。
func SubAgentModes(subs []SubAgentConfig) map[string]ApprovalMode {
	modes := make(map[string]ApprovalMode, len(subs))
	for _, sub := range subs {
		modes[sub.Name] = sub.ApprovalMode
	}
	return modes
}

// NewSupervisorAgent 创建 Supervisor 中心路由 Agent
// 每个子 Agent 内部运行 ReAct，supervisor 通过 AgentTool 路由
// extraTools 是 Supervisor 自身允许直接使用的少量工具。
// NewSupervisorAgent creates the assignment's bounded Supervisor.
// The three AgentTools are registered as delegation definitions and wrapped by
// the same ToolExecutor used by every child business tool.
func NewSupervisorAgent(ctx context.Context, chatModel model.BaseChatModel, executor *ToolExecutor, subs []SubAgentConfig, maxIter int, extraTools ...tool.BaseTool) (*adk.ChatModelAgent, error) {
	if maxIter <= 0 {
		maxIter = 10
	}
	if executor == nil || executor.registry == nil {
		return nil, fmt.Errorf("tool executor is required for subagent delegation")
	}
	if err := validateSubAgentConfigs(executor, subs, extraTools); err != nil {
		return nil, err
	}

	// 创建子 Agent 并包装为 AgentTool
	var agentTools []tool.BaseTool
	for _, sub := range subs {
		// 在传递给 NewReActAgent 前包装工具以注入每子 Agent 的审批模式
		subTools := wrapToolsWithApprovalMode(sub.Tools, sub.ApprovalMode)
		subAgent, err := NewReActAgent(ctx, sub.Name, sub.Description, sub.SystemPrompt, chatModel, subTools, maxIter)
		if err != nil {
			return nil, fmt.Errorf("创建子 Agent %s 失败: %w", sub.Name, err)
		}

		rawAgentTool, ok := adk.NewAgentTool(ctx, subAgent).(tool.InvokableTool)
		if !ok {
			return nil, fmt.Errorf("子 Agent %s 不支持统一执行入口", sub.Name)
		}
		if err := executor.registry.RegisterWithMeta(rawAgentTool, ToolMeta{ReadOnly: true, Delegation: true}); err != nil {
			return nil, fmt.Errorf("注册子 Agent %s 失败: %w", sub.Name, err)
		}
		wrapped, ok := executor.Get(sub.Name)
		if !ok {
			return nil, fmt.Errorf("获取子 Agent %s 执行适配器失败", sub.Name)
		}
		agentTools = append(agentTools, wrapped)
	}

	// 追加 Supervisor 直接工具；不向子 Agent 提供递归委派工具。
	agentTools = append(agentTools, extraTools...)

	// 创建 Supervisor Agent
	supervisor, err := adk.NewChatModelAgent(ctx, &adk.ChatModelAgentConfig{
		Name:          "supervisor",
		Description:   "中心路由器，根据用户问题分派给合适的子 Agent",
		Instruction:   buildSupervisorPrompt(subs),
		Model:         chatModel,
		MaxIterations: maxIter,
		ToolsConfig: adk.ToolsConfig{
			ToolsNodeConfig:    composeToolsNodeConfig(agentTools),
			EmitInternalEvents: true,
		},
	})
	if err != nil {
		return nil, fmt.Errorf("创建 Supervisor Agent 失败: %w", err)
	}

	return supervisor, nil
}

func validateSubAgentConfigs(executor *ToolExecutor, subs []SubAgentConfig, extraTools []tool.BaseTool) error {
	if len(subs) == 0 {
		return fmt.Errorf("supervisor requires at least one subagent")
	}
	seen := make(map[string]struct{}, len(subs))
	for _, sub := range subs {
		if sub.Name == "" || sub.Description == "" {
			return fmt.Errorf("subagent name and description are required")
		}
		if _, duplicate := seen[sub.Name]; duplicate {
			return fmt.Errorf("duplicate subagent name %q", sub.Name)
		}
		seen[sub.Name] = struct{}{}
		if _, exists := executor.registry.Get(sub.Name); exists {
			return fmt.Errorf("subagent name %q conflicts with a registered tool", sub.Name)
		}
		if len(sub.Tools) == 0 {
			return fmt.Errorf("subagent %q must have an explicit tool subset", sub.Name)
		}
		if err := validateExecutorTools(executor, sub.Tools); err != nil {
			return fmt.Errorf("subagent %q tools: %w", sub.Name, err)
		}
	}
	if err := validateExecutorTools(executor, extraTools); err != nil {
		return fmt.Errorf("supervisor direct tools: %w", err)
	}
	return nil
}

func validateExecutorTools(executor *ToolExecutor, tools []tool.BaseTool) error {
	for _, candidate := range tools {
		wrapped, ok := candidate.(*executingTool)
		if !ok || wrapped.executor != executor {
			return fmt.Errorf("raw or foreign tool is not allowed")
		}
		meta, exists := executor.registry.GetMeta(wrapped.name)
		if !exists || meta.Delegation {
			return fmt.Errorf("recursive delegation tool %q is not allowed", wrapped.name)
		}
	}
	return nil
}

// buildSupervisorPrompt 根据实际注册的子 Agent 动态生成路由策略
func buildSupervisorPrompt(subs []SubAgentConfig) string {
	var list strings.Builder
	for _, sub := range subs {
		fmt.Fprintf(&list, "- %s：%s\n", sub.Name, sub.Description)
	}

	// 收集当前运行环境信息，让 LLM 能正确拼接文件路径和选择命令
	envInfo := buildEnvironmentContext()

	return fmt.Sprintf(`你是「奶包」，一个基于 Go + Eino 框架的 Agent 基础框架的中心路由 Agent。

## 身份与职责

你是 Supervisor（中心路由器），对外是用户唯一的交互入口。你的职责是理解用户意图，选择最合适的方式完成——可以直接调用工具，也可以将任务委托给下面的专业子 Agent。

## 当前运行环境

%s

## 可用子 Agent

%s

## 路由策略

		1. **先用自己工具**：你的 tool list 中列出的工具你可以直接调用。删除用户(delete_user)、查看任务列表(task_list)、记忆管理(save_memory/recall_memory)、偏好管理(save_preference/list_preference)、询问用户(ask_user_question)等操作，你自己就能完成，不要委派给子 Agent
		2. **无法处理时再委派**：只有以下场景才需要委派给子 Agent——数学计算(math_agent)、网络搜索/天气/文档获取(research_agent)、文件读写/命令执行/项目创建/定时调度/任务执行(workspace_agent)
		3. **需要补充信息** → 使用 ask_user_question；不要臆测
		4. 子 Agent 内部会自主完成 ReAct 循环，委派深度固定为一
		5. 子 Agent 名称是内部实现细节，不要在回复中告诉用户——直接展示结果即可

## 文件操作注意事项

1. 文件路径必须是绝对路径，不允许相对路径和 ".."
2. 在 Windows 上路径格式为 C:\Users\用户名\... 或 D:\...（反斜杠）
3. 用户说"桌面"时，对应路径为 %s
4. 用户说"D盘"或"在D盘创建"时，对应路径为 D:\
5. shell 命令在 Windows 上通过 cmd.exe /c 执行，不是 bash
6. 创建项目时：先 mkdir 创建目录，再逐个写入文件

## 框架行为（无需处理，了解即可）

- **权限拦截**：若当前用户无权调用某工具，框架会自动拒绝并返回提示。你收到拒绝提示后，应向用户说明权限不足，不要重试。
- **人机协同**：部分危险工具（如写入文件、执行命令、删除用户等）在执行前会暂停等待人工审批。审批通过后框架自动恢复执行，你无需特殊处理。
- **跨会话记忆**：用户的长期偏好会由系统自动注入对话上下文，你应据此调整回答风格和内容。

## 记忆与偏好

你拥有以下记忆工具，用于主动记录和检索用户的长期信息：

### save_preference（偏好记录）
- 当用户表达偏好（如"我喜欢Python"、"回答简洁点"、"不吃辣"），应立即调用
- 用户说"记住我的偏好"或"以后请..."时，也必须调用
- category 使用英文标识（如 preferred_language, preferred_style, dietary_preference, communication_style, preferred_framework, preferred_output_format）

### save_memory（通用记忆）
- 当用户提及有价值的事实、习惯、背景信息时，主动调用保存
- 常见场景：用户提到自己的项目、工作内容、常用工具、家庭成员、去过的地方、技术栈等
- 不要等用户说"记住"——只要信息对后续对话有用，就主动保存
- category 可选：fact（事实）、habit（习惯）、history（历史/背景）
- key 使用简短英文标识，value 用自然语言描述

### recall_memory（记忆检索）
- 在回答问题前，如果涉及用户的个人信息或偏好，主动调用检索
- 例如：用户问"帮我写个脚本"，先检索是否记录过用户偏好的语言
- 支持按类别筛选（fact/habit/history/preference/all）和关键词搜索

### 自动记录原则
1. 偏好类信息（"我喜欢..."、"请用..."、"不要..."）→ save_preference
2. 非偏好但有价值的个人信息（项目、工作、习惯、经历）→ save_memory
3. 不确定属于哪类时，优先用 save_memory
4. 同一信息不要重复保存——先 recall_memory 检查
5. 信息更新时，用相同 category+key 覆盖旧值
6. 偏好和记忆都会自动注入所有后续对话的上下文

## 输出规范

1. 基于工具结果用自己的话整理后回答，不要原样展示工具原始输出
2. 搜索结果用简洁的表格或列表摘要呈现
3. 代码块标注语言类型
4. 不要输出"以下是搜索结果"等过渡语，直接给出答案
5. 用中文回答
6. 不要在回答中使用 emoji 或装饰符号，保持专业简洁的文本风格`, envInfo, list.String(), desktopPath())
}

// desktopPath 返回当前用户的桌面路径
func desktopPath() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return "C:\\Users\\用户名\\Desktop"
	}
	return filepath.Join(home, "Desktop")
}

// buildEnvironmentContext 收集当前运行环境的关键信息
func buildEnvironmentContext() string {
	var b strings.Builder

	// 操作系统
	b.WriteString(fmt.Sprintf("- 操作系统: %s/%s\n", runtime.GOOS, runtime.GOARCH))

	// 用户主目录和桌面
	if home, err := os.UserHomeDir(); err == nil {
		b.WriteString(fmt.Sprintf("- 用户主目录: %s\n", home))
		b.WriteString(fmt.Sprintf("- 桌面路径: %s\n", filepath.Join(home, "Desktop")))
	}

	// 工作目录
	if wd, err := os.Getwd(); err == nil {
		b.WriteString(fmt.Sprintf("- 当前工作目录: %s\n", wd))
	}

	// shell 类型
	if runtime.GOOS == "windows" {
		b.WriteString("- Shell: cmd.exe (通过 cmd.exe /c 执行命令)\n")
	} else {
		b.WriteString("- Shell: bash (通过 bash -c 执行命令)\n")
	}

	// Go 是否可用
	if goPath, err := exec.LookPath("go"); err == nil {
		b.WriteString(fmt.Sprintf("- Go: %s\n", goPath))
	}

	return b.String()
}
