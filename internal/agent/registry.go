package agent

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/schema"

	builtintools "basic_agent/internal/agent/tools"
)

// ToolMeta 工具元信息，借鉴 Claude Code 的 Tool 接口模式
// ReadOnly/Destructive/HITLAdminSkip 对应 CC 的 isReadOnly/isDestructive/requiresUserInteraction
type ToolMeta struct {
	Name          string
	ReadOnly      bool // 只读工具永远不需要 HITL（如天气、计算器、搜索）
	SafeWrite     bool // 明确的低风险、用户作用域写操作，不需要 HITL（如保存偏好）
	Destructive   bool // 危险写操作，非 admin 需要 HITL 审批（如 write、bash）
	HITLRequired  bool // 显式标记：始终需要 HITL（不受 admin bypass 影响）
	HITLAdminSkip bool // admin 跳过 HITL，visitor 需审批（如 edit）
	Delegation    bool // 调用静态子 Agent；仍必须经过 Executor、超时与审计
}

// ToolRegistry 工具注册中心
type ToolRegistry struct {
	mu    sync.RWMutex
	tools map[string]tool.InvokableTool
	infos map[string]*schema.ToolInfo
	metas map[string]ToolMeta
}

// NewToolRegistry 创建工具注册表
func NewToolRegistry() *ToolRegistry {
	return &ToolRegistry{
		tools: make(map[string]tool.InvokableTool),
		infos: make(map[string]*schema.ToolInfo),
		metas: make(map[string]ToolMeta),
	}
}

var (
	ErrToolPolicyMissing   = fmt.Errorf("tool risk policy is required")
	ErrDuplicateTool       = fmt.Errorf("tool name is already registered")
	ErrInvalidToolMetadata = fmt.Errorf("invalid tool metadata")
)

// Register intentionally fails closed because a tool without risk metadata
// cannot be authorized safely.
func (r *ToolRegistry) Register(t tool.InvokableTool) error {
	return r.RegisterWithMeta(t, ToolMeta{})
}

func validateToolMeta(meta ToolMeta) error {
	hasRiskPolicy := meta.ReadOnly || meta.SafeWrite || meta.Destructive || meta.HITLRequired || meta.HITLAdminSkip
	if !hasRiskPolicy {
		return ErrToolPolicyMissing
	}
	if meta.ReadOnly && (meta.Destructive || meta.HITLRequired || meta.HITLAdminSkip) {
		return fmt.Errorf("%w: read-only conflicts with write/approval flags", ErrInvalidToolMetadata)
	}
	if meta.SafeWrite && (meta.ReadOnly || meta.Destructive || meta.HITLRequired || meta.HITLAdminSkip) {
		return fmt.Errorf("%w: safe-write conflicts with read-only/destructive/approval flags", ErrInvalidToolMetadata)
	}
	if meta.HITLRequired && meta.HITLAdminSkip {
		return fmt.Errorf("%w: mandatory approval cannot allow an admin skip", ErrInvalidToolMetadata)
	}
	if meta.Delegation && !meta.ReadOnly {
		return fmt.Errorf("%w: delegation must use a read-only outer policy", ErrInvalidToolMetadata)
	}
	return nil
}

// RegisterWithMeta only registers definitions. Execution, validation,
// authorization, approval, timeouts and auditing belong to ToolExecutor.
func (r *ToolRegistry) RegisterWithMeta(t tool.InvokableTool, meta ToolMeta) error {
	if t == nil {
		return fmt.Errorf("tool is required")
	}
	if err := validateToolMeta(meta); err != nil {
		return err
	}

	info, err := t.Info(context.Background())
	if err != nil {
		return fmt.Errorf("获取工具信息失败: %w", err)
	}
	if info == nil || strings.TrimSpace(info.Name) == "" {
		return fmt.Errorf("tool name is required")
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	name := info.Name
	if _, exists := r.tools[name]; exists {
		return fmt.Errorf("%w: %s", ErrDuplicateTool, name)
	}

	meta.Name = name
	r.tools[name] = t
	r.infos[name] = info
	r.metas[name] = meta
	return nil
}

// Get returns the raw definition for ToolExecutor. Callers must never invoke
// the returned tool directly on a user-controlled path.
func (r *ToolRegistry) Get(name string) (tool.InvokableTool, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	return t, ok
}

func (r *ToolRegistry) getDefinition(name string) (tool.InvokableTool, *schema.ToolInfo, ToolMeta, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	t, ok := r.tools[name]
	if !ok {
		return nil, nil, ToolMeta{}, false
	}
	return t, r.infos[name], r.metas[name], true
}

// GetMeta 获取工具元信息
func (r *ToolRegistry) GetMeta(name string) (ToolMeta, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	m, ok := r.metas[name]
	return m, ok
}

// ListTools 返回所有工具信息列表
func (r *ToolRegistry) ListTools() []*schema.ToolInfo {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.infos))
	for name := range r.infos {
		names = append(names, name)
	}
	sort.Strings(names)
	infos := make([]*schema.ToolInfo, 0, len(names))
	for _, name := range names {
		infos = append(infos, r.infos[name])
	}
	return infos
}

// ListToolsWithMeta 返回所有工具信息及元信息
func (r *ToolRegistry) ListToolsWithMeta() []ToolMeta {
	r.mu.RLock()
	defer r.mu.RUnlock()

	names := make([]string, 0, len(r.metas))
	for name := range r.metas {
		names = append(names, name)
	}
	sort.Strings(names)
	metas := make([]ToolMeta, 0, len(names))
	for _, name := range names {
		metas = append(metas, r.metas[name])
	}
	return metas
}

// RegisterAllTools 注册所有内置工具
func (r *ToolRegistry) RegisterAllTools() error {
	// --- 业务工具 ---
	// ReadOnly 工具：只读，永远不需要 HITL
	weatherTool, err := utils.InferTool[builtintools.WeatherParams, string](
		"get_weather", "查询指定城市的天气",
		builtintools.WeatherTool,
	)
	if err != nil {
		return fmt.Errorf("注册天气工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(weatherTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	calcTool, err := utils.InferTool[builtintools.CalculatorParams, string](
		"calculator", "计算数学表达式",
		builtintools.CalculatorTool,
	)
	if err != nil {
		return fmt.Errorf("注册计算器工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(calcTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	// Destructive + HITLRequired：仅 admin 可用（RBAC 拦截 visitor），admin 跳过 HITL
	deleteTool, err := utils.InferTool[builtintools.DeleteUserParams, string](
		"delete_user", "删除用户（危险操作，需要审批）",
		builtintools.DeleteUserTool,
	)
	if err != nil {
		return fmt.Errorf("注册删除用户工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(deleteTool, ToolMeta{Destructive: true, HITLRequired: true}); err != nil {
		return err
	}

	// --- 文件工具 ---
	readTool, err := utils.InferTool[builtintools.ReadParams, string](
		"read", "读取文件内容，带行号输出",
		builtintools.ReadTool,
	)
	if err != nil {
		return fmt.Errorf("注册读取工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(readTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	// Destructive：visitor 可用但需 HITL 审批，admin 跳过 HITL
	writeTool, err := utils.InferTool[builtintools.WriteParams, string](
		"write", "创建或覆盖文件（需要审批）",
		builtintools.WriteTool,
	)
	if err != nil {
		return fmt.Errorf("注册写入工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(writeTool, ToolMeta{Destructive: true, HITLAdminSkip: true}); err != nil {
		return err
	}

	batchWriteTool, err := utils.InferTool[builtintools.BatchWriteParams, string](
		"batch_write", "一次写入同一任务的多个文件并自动创建父目录；用于将项目创建合并为一次审批",
		builtintools.BatchWriteTool,
	)
	if err != nil {
		return fmt.Errorf("注册批量写入工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(batchWriteTool, ToolMeta{Destructive: true, HITLAdminSkip: true}); err != nil {
		return err
	}

	// HITLAdminSkip：visitor 可用但需 HITL 审批，admin 跳过 HITL
	editTool, err := utils.InferTool[builtintools.EditParams, string](
		"edit", "在文件中执行精确字符串替换",
		builtintools.EditTool,
	)
	if err != nil {
		return fmt.Errorf("注册编辑工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(editTool, ToolMeta{HITLAdminSkip: true}); err != nil {
		return err
	}

	globTool, err := utils.InferTool[builtintools.GlobParams, string](
		"glob", "按 glob 模式匹配文件路径",
		builtintools.GlobTool,
	)
	if err != nil {
		return fmt.Errorf("注册 glob 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(globTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	grepTool, err := utils.InferTool[builtintools.GrepParams, string](
		"grep", "在文件中搜索正则表达式模式",
		builtintools.GrepTool,
	)
	if err != nil {
		return fmt.Errorf("注册 grep 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(grepTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	notebookTool, err := utils.InferTool[builtintools.NotebookEditParams, string](
		"notebook_edit", "编辑 Jupyter Notebook 单元格",
		builtintools.NotebookTool,
	)
	if err != nil {
		return fmt.Errorf("注册 notebook 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(notebookTool, ToolMeta{Destructive: true, HITLAdminSkip: true}); err != nil {
		return err
	}

	// --- Shell 工具 ---
	// Arbitrary shell execution can access paths that cannot be robustly
	// sandboxed by parsing a command string. It therefore always requires an
	// exact human approval, including for admin callers.
	bashTool, err := utils.InferTool[builtintools.BashParams, string](
		"bash", "执行 shell 命令（需要审批）",
		builtintools.BashTool,
	)
	if err != nil {
		return fmt.Errorf("注册 bash 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(bashTool, ToolMeta{Destructive: true, HITLRequired: true}); err != nil {
		return err
	}

	taskOutputTool, err := utils.InferTool[builtintools.TaskOutputParams, string](
		"task_output", "获取后台任务的输出",
		builtintools.TaskOutputTool,
	)
	if err != nil {
		return fmt.Errorf("注册 task_output 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(taskOutputTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	taskStopTool, err := utils.InferTool[builtintools.TaskStopParams, string](
		"task_stop", "停止后台任务",
		builtintools.TaskStopTool,
	)
	if err != nil {
		return fmt.Errorf("注册 task_stop 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(taskStopTool, ToolMeta{HITLAdminSkip: true}); err != nil {
		return err
	}

	// --- Web 工具 ---
	webFetchTool, err := utils.InferTool[builtintools.WebFetchParams, string](
		"web_fetch", "获取 URL 内容并转为文本",
		builtintools.WebFetchTool,
	)
	if err != nil {
		return fmt.Errorf("注册 web_fetch 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(webFetchTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	webSearchTool, err := utils.InferTool[builtintools.WebSearchParams, string](
		"web_search", "搜索互联网",
		builtintools.WebSearchTool,
	)
	if err != nil {
		return fmt.Errorf("注册 web_search 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(webSearchTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	// --- 任务追踪工具 ---
	taskCreateTool, err := utils.InferTool[builtintools.TaskCreateParams, string](
		"task_create", "创建追踪任务",
		builtintools.TaskCreateTool,
	)
	if err != nil {
		return fmt.Errorf("注册 task_create 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(taskCreateTool, ToolMeta{SafeWrite: true}); err != nil {
		return err
	}

	taskGetTool, err := utils.InferTool[builtintools.TaskGetParams, string](
		"task_get", "获取任务详情",
		builtintools.TaskGetTool,
	)
	if err != nil {
		return fmt.Errorf("注册 task_get 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(taskGetTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	taskListTool, err := utils.InferTool[builtintools.TaskListParams, string](
		"task_list", "列出所有任务",
		builtintools.TaskListTool,
	)
	if err != nil {
		return fmt.Errorf("注册 task_list 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(taskListTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	taskUpdateTool, err := utils.InferTool[builtintools.TaskUpdateParams, string](
		"task_update", "更新任务状态",
		builtintools.TaskUpdateTool,
	)
	if err != nil {
		return fmt.Errorf("注册 task_update 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(taskUpdateTool, ToolMeta{SafeWrite: true}); err != nil {
		return err
	}

	// --- Cron 工具 ---
	cronCreateTool, err := utils.InferTool[builtintools.CronCreateParams, string](
		"cron_create", "创建定时任务",
		builtintools.CronCreateTool,
	)
	if err != nil {
		return fmt.Errorf("注册 cron_create 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(cronCreateTool, ToolMeta{HITLAdminSkip: true}); err != nil {
		return err
	}

	cronDeleteTool, err := utils.InferTool[builtintools.CronDeleteParams, string](
		"cron_delete", "删除定时任务",
		builtintools.CronDeleteTool,
	)
	if err != nil {
		return fmt.Errorf("注册 cron_delete 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(cronDeleteTool, ToolMeta{HITLAdminSkip: true}); err != nil {
		return err
	}

	cronListTool, err := utils.InferTool[builtintools.CronListParams, string](
		"cron_list", "列出所有定时任务",
		builtintools.CronListTool,
	)
	if err != nil {
		return fmt.Errorf("注册 cron_list 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(cronListTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	// --- 交互工具 ---
	askUserTool, err := utils.InferTool[builtintools.AskUserQuestionParams, string](
		"ask_user_question", "询问用户问题并等待回复",
		builtintools.AskUserQuestionTool,
	)
	if err != nil {
		return fmt.Errorf("注册 ask_user_question 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(askUserTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	enterPlanTool, err := utils.InferTool[builtintools.EnterPlanModeParams, string](
		"enter_plan_mode", "进入规划模式",
		builtintools.EnterPlanModeTool,
	)
	if err != nil {
		return fmt.Errorf("注册 enter_plan_mode 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(enterPlanTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	exitPlanTool, err := utils.InferTool[builtintools.ExitPlanModeParams, string](
		"exit_plan_mode", "退出规划模式",
		builtintools.ExitPlanModeTool,
	)
	if err != nil {
		return fmt.Errorf("注册 exit_plan_mode 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(exitPlanTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	enterWTTool, err := utils.InferTool[builtintools.EnterWorktreeParams, string](
		"enter_worktree", "创建或切换 git worktree",
		builtintools.EnterWorktreeTool,
	)
	if err != nil {
		return fmt.Errorf("注册 enter_worktree 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(enterWTTool, ToolMeta{HITLAdminSkip: true}); err != nil {
		return err
	}

	exitWTTool, err := utils.InferTool[builtintools.ExitWorktreeParams, string](
		"exit_worktree", "退出 git worktree",
		builtintools.ExitWorktreeTool,
	)
	if err != nil {
		return fmt.Errorf("注册 exit_worktree 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(exitWTTool, ToolMeta{HITLAdminSkip: true}); err != nil {
		return err
	}

	// --- 偏好记录工具 ---
	savePrefTool, err := utils.InferTool[builtintools.SavePreferenceParams, string](
		"save_preference", "记录或更新用户偏好（如编程语言、回答风格、饮食偏好等）",
		builtintools.SavePreferenceTool,
	)
	if err != nil {
		return fmt.Errorf("注册 save_preference 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(savePrefTool, ToolMeta{SafeWrite: true}); err != nil {
		return err
	}

	listPrefTool, err := utils.InferTool[builtintools.ListPreferenceParams, string](
		"list_preference", "查看当前用户的已记录偏好",
		builtintools.ListPreferenceTool,
	)
	if err != nil {
		return fmt.Errorf("注册 list_preference 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(listPrefTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	// --- 通用记忆工具 ---
	saveMemTool, err := utils.InferTool[builtintools.SaveMemoryParams, string](
		"save_memory", "保存用户的事实、习惯或历史信息到长期记忆",
		builtintools.SaveMemoryTool,
	)
	if err != nil {
		return fmt.Errorf("注册 save_memory 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(saveMemTool, ToolMeta{SafeWrite: true}); err != nil {
		return err
	}

	recallMemTool, err := utils.InferTool[builtintools.RecallMemoryParams, string](
		"recall_memory", "搜索和查看用户的长期记忆（偏好、事实、习惯、历史）",
		builtintools.RecallMemoryTool,
	)
	if err != nil {
		return fmt.Errorf("注册 recall_memory 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(recallMemTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	// --- MCP 工具 ---
	dingtalkTool, err := utils.InferTool[builtintools.DingtalkContentParams, string](
		"mcp_dingtalk", "获取钉钉文档内容",
		builtintools.DingtalkContentTool,
	)
	if err != nil {
		return fmt.Errorf("注册 mcp_dingtalk 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(dingtalkTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	wpsTool, err := utils.InferTool[builtintools.WPSContentParams, string](
		"mcp_wps", "获取 WPS 文档内容",
		builtintools.WPSContentTool,
	)
	if err != nil {
		return fmt.Errorf("注册 mcp_wps 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(wpsTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	// --- 数据管理工具 ---
	listUsersTool, err := utils.InferTool[builtintools.ListUsersParams, string](
		"list_users", "查看所有用户列表（仅管理员，不含密码）",
		builtintools.ListUsersTool,
	)
	if err != nil {
		return fmt.Errorf("注册 list_users 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(listUsersTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	listThreadsTool, err := utils.InferTool[builtintools.ListThreadsParams, string](
		"list_threads", "列出对话线程（管理员可查看其他用户的）",
		builtintools.ListThreadsTool,
	)
	if err != nil {
		return fmt.Errorf("注册 list_threads 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(listThreadsTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	getThreadHistoryTool, err := utils.InferTool[builtintools.GetThreadHistoryParams, string](
		"get_thread_history", "查看对话消息记录（管理员可查看其他用户的）",
		builtintools.GetThreadHistoryTool,
	)
	if err != nil {
		return fmt.Errorf("注册 get_thread_history 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(getThreadHistoryTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	deleteThreadTool, err := utils.InferTool[builtintools.DeleteThreadParams, string](
		"delete_thread", "删除对话线程（管理员可删除其他用户的；提供 target_user_id 不提供 thread_id 则删除该用户全部线程）",
		builtintools.DeleteThreadTool,
	)
	if err != nil {
		return fmt.Errorf("注册 delete_thread 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(deleteThreadTool, ToolMeta{Destructive: true, HITLAdminSkip: true}); err != nil {
		return err
	}

	adminRecallMemTool, err := utils.InferTool[builtintools.AdminRecallMemoryParams, string](
		"admin_recall_memory", "查看任意用户的长期记忆（仅管理员）",
		builtintools.AdminRecallMemoryTool,
	)
	if err != nil {
		return fmt.Errorf("注册 admin_recall_memory 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(adminRecallMemTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	adminSaveMemTool, err := utils.InferTool[builtintools.AdminSaveMemoryParams, string](
		"admin_save_memory", "写入或修改任意用户的长期记忆（仅管理员）",
		builtintools.AdminSaveMemoryTool,
	)
	if err != nil {
		return fmt.Errorf("注册 admin_save_memory 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(adminSaveMemTool, ToolMeta{SafeWrite: true}); err != nil {
		return err
	}

	deleteMemoryTool, err := utils.InferTool[builtintools.DeleteMemoryParams, string](
		"delete_memory", "删除记忆键（管理员可删除其他用户的记忆）",
		builtintools.DeleteMemoryTool,
	)
	if err != nil {
		return fmt.Errorf("注册 delete_memory 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(deleteMemoryTool, ToolMeta{Destructive: true, HITLAdminSkip: true}); err != nil {
		return err
	}

	listSessionsTool, err := utils.InferTool[builtintools.ListSessionsParams, string](
		"list_sessions", "列出活跃会话（仅管理员，可按用户过滤）",
		builtintools.ListSessionsTool,
	)
	if err != nil {
		return fmt.Errorf("注册 list_sessions 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(listSessionsTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	deleteSessionTool, err := utils.InferTool[builtintools.DeleteSessionParams, string](
		"delete_session", "终止会话/强制登出（仅管理员）",
		builtintools.DeleteSessionTool,
	)
	if err != nil {
		return fmt.Errorf("注册 delete_session 工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(deleteSessionTool, ToolMeta{Destructive: true, HITLAdminSkip: true}); err != nil {
		return err
	}

	// --- 代码上下文搜索工具 ---
	codeSearchTool, err := utils.InferTool[builtintools.CodeSearchParams, string](
		"code_search", "在文件中搜索正则表达式并显示上下文行（类似 grep -C）",
		builtintools.CodeSearchTool,
	)
	if err != nil {
		return fmt.Errorf("注册代码搜索工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(codeSearchTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	// --- 记忆搜索工具 ---
	memorySearchTool, err := utils.InferTool[builtintools.MemorySearchParams, string](
		"memory_search", "按关键词搜索长期记忆并按相关性排序",
		builtintools.MemorySearchTool,
	)
	if err != nil {
		return fmt.Errorf("注册记忆搜索工具失败: %w", err)
	}
	if err := r.RegisterWithMeta(memorySearchTool, ToolMeta{ReadOnly: true}); err != nil {
		return err
	}

	return nil
}
// 已废弃，请使用 RegisterAllTools
func (r *ToolRegistry) RegisterBuiltinTools() error {
	return r.RegisterAllTools()
}

// composeToolsNodeConfig 构建 ToolsNodeConfig
func composeToolsNodeConfig(tools []tool.BaseTool) compose.ToolsNodeConfig {
	return compose.ToolsNodeConfig{
		Tools:               tools,
		ExecuteSequentially: false,
	}
}
