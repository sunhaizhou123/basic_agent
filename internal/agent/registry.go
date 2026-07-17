package agent

import (
	"context"
	"fmt"
	"sync"

	"basic_agent/internal/auth"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	builtintools "basic_agent/internal/agent/tools"
)

// aclTool 包装工具，在执行前进行 ACL 校验
// 这是"框架统一拦截"的实现：校验逻辑集中在包装层，工具本身无感知
type aclTool struct {
	inner    tool.InvokableTool
	toolName string
}

// Info 返回工具元信息（直接透传）
func (t *aclTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return t.inner.Info(ctx)
}

// InvokableRun 执行工具前进行 ACL 校验
func (t *aclTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	// 框架统一拦截：检查权限
	if err := auth.ACLInterceptor(ctx, t.toolName); err != nil {
		// 权限不足时将原因回灌给 LLM
		return "", err
	}
	return t.inner.InvokableRun(ctx, argumentsInJSON, opts...)
}

// ToolRegistry 工具注册中心
type ToolRegistry struct {
	mu      sync.RWMutex
	tools   map[string]tool.InvokableTool
	wrapped map[string]tool.InvokableTool // ACL 包装后的工具
}

// NewToolRegistry 创建工具注册表
func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{
		tools:   make(map[string]tool.InvokableTool),
		wrapped: make(map[string]tool.InvokableTool),
	}
}

// Register 注册工具（自动包装 ACL 拦截层）
func (r *ToolRegistry) Register(t tool.InvokableTool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	info, err := t.Info(context.Background())
	if err != nil {
		return fmt.Errorf("获取工具信息失败: %w", err)
	}

	r.tools[info.Name] = t
	// 包装 ACL 拦截层
	r.wrapped[info.Name] = &aclTool{inner: t, toolName: info.Name}
	return nil
}

// Get 获取 ACL 包装后的工具
func (r *ToolRegistry) Get(name string) (tool.InvokableTool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.wrapped[name]
	return t, ok
}

// ListTools 返回所有工具信息列表
func (r *ToolRegistry) ListTools() []*schema.ToolInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var infos []*schema.ToolInfo
	for _, t := range r.tools {
		info, err := t.Info(context.Background())
		if err == nil {
			infos = append(infos, info)
		}
	}
	return infos
}

// GetBaseTools 返回 ACL 包装后的工具列表（供 adk 使用）
func (r *ToolRegistry) GetBaseTools() []tool.BaseTool {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var tools []tool.BaseTool
	for _, t := range r.wrapped {
		tools = append(tools, t)
	}
	return tools
}

// RegisterBuiltinTools 注册所有内置工具
func (r *ToolRegistry) RegisterBuiltinTools() error {
	// 天气查询
	weatherTool, err := utils.InferTool[builtintools.WeatherParams, string](
		"get_weather", "查询指定城市的天气",
		builtintools.WeatherTool,
	)
	if err != nil {
		return fmt.Errorf("注册天气工具失败: %w", err)
	}
	if err := r.Register(weatherTool); err != nil {
		return err
	}

	// 计算器
	calcTool, err := utils.InferTool[builtintools.CalculatorParams, string](
		"calculator", "计算数学表达式",
		builtintools.CalculatorTool,
	)
	if err != nil {
		return fmt.Errorf("注册计算器工具失败: %w", err)
	}
	if err := r.Register(calcTool); err != nil {
		return err
	}

	// Grep
	grepTool, err := utils.InferTool[builtintools.GrepParams, string](
		"grep_file", "在文本中搜索模式",
		builtintools.GrepTool,
	)
	if err != nil {
		return fmt.Errorf("注册 grep 工具失败: %w", err)
	}
	if err := r.Register(grepTool); err != nil {
		return err
	}

	// 删除用户（危险工具，用于 HITL 演示）
	deleteTool, err := utils.InferTool[builtintools.DeleteUserParams, string](
		"delete_user", "删除用户（危险操作，需要审批）",
		builtintools.DeleteUserTool,
	)
	if err != nil {
		return fmt.Errorf("注册删除用户工具失败: %w", err)
	}
	if err := r.Register(deleteTool); err != nil {
		return err
	}

	return nil
}

// composeToolsNodeConfig 构建 ToolsNodeConfig
func composeToolsNodeConfig(tools []tool.BaseTool) compose.ToolsNodeConfig {
	return compose.ToolsNodeConfig{
		Tools: tools,
	}
}
