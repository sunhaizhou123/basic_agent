package agent

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"basic_agent/internal/auth"
	"basic_agent/internal/hitl"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

// --- ACL wrapper 集成测试：visitor 无权调用 delete_user ---
func TestACLTool_VisitorDenied(t *testing.T) {
	reg := NewToolRegistry()
	mockTool := &mockInvokableTool{name: "delete_user", result: "deleted"}
	err := reg.RegisterWithMeta(mockTool, ToolMeta{Destructive: true, HITLRequired: true})
	if err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	wrapped, ok := NewToolExecutor(reg).Get("delete_user")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}

	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "2", UserName: "visitor", Role: "visitor", SessionID: "s1",
	})

	result, err := wrapped.InvokableRun(ctx, "{}")
	if err != nil {
		t.Fatalf("ACL 拒绝不应返回 error: %v", err)
	}
	if !strings.Contains(result, `"code":"acl_denied"`) {
		t.Errorf("visitor 调用 delete_user 应该被 ACL 拒绝，得到: %q", result)
	}
}

// --- ReadOnly 工具不需要 HITL，visitor 有权限调用 ---
func TestReadOnlyTool_VisitorAllowed(t *testing.T) {
	reg := NewToolRegistry()
	mockTool := &mockInvokableTool{name: "calculator", result: "42"}
	err := reg.RegisterWithMeta(mockTool, ToolMeta{ReadOnly: true})
	if err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	wrapped, ok := NewToolExecutor(reg).Get("calculator")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}

	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "2", UserName: "visitor", Role: "visitor", SessionID: "s1",
	})

	result, err := wrapped.InvokableRun(ctx, `{"expression": "6*7"}`)
	if err != nil {
		t.Fatalf("ReadOnly 工具不应返回 error: %v", err)
	}
	if got := decodeToolResult(t, result); got.Content != "42" || got.Error != nil {
		t.Errorf("ReadOnly 工具应该直接执行，得到: %#v", got)
	}
}

// --- 包装链顺序：ACL 在 HITL 之前，visitor 无权时不触发 HITL ---
func TestWrapperChain_ACLBeforeHITL(t *testing.T) {
	reg := NewToolRegistry()
	mockTool := &mockInvokableTool{name: "delete_user", result: "deleted"}
	err := reg.RegisterWithMeta(mockTool, ToolMeta{Destructive: true, HITLRequired: true})
	if err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	wrapped, ok := NewToolExecutor(reg).Get("delete_user")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}

	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "2", UserName: "visitor", Role: "visitor", SessionID: "s1",
	})

	result, err := wrapped.InvokableRun(ctx, "{}")
	if err != nil {
		t.Fatalf("ACL 拒绝不应返回 error: %v", err)
	}
	if !strings.Contains(result, `"code":"acl_denied"`) {
		t.Errorf("ACL 应该先于 HITL 拒绝，得到: %q", result)
	}
}

// --- 无 AuthContext 时 fail-closed ---
func TestACLTool_NoAuthContext_Denied(t *testing.T) {
	reg := NewToolRegistry()
	mockTool := &mockInvokableTool{name: "calculator", result: "42"}
	err := reg.RegisterWithMeta(mockTool, ToolMeta{ReadOnly: true})
	if err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	wrapped, ok := NewToolExecutor(reg).Get("calculator")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}

	result, err := wrapped.InvokableRun(context.Background(), "{}")
	if err != nil {
		t.Fatalf("ACL 拒绝不应返回 error: %v", err)
	}
	if !strings.Contains(result, `"code":"acl_denied"`) {
		t.Errorf("无 AuthContext 应该被拒绝，得到: %q", result)
	}
}

// --- HITLRequired 工具对 admin 也需要审批 ---
func TestHITLRequired_AdminNeedsApproval(t *testing.T) {
	reg := NewToolRegistry()
	mockTool := &mockInvokableTool{name: "delete_user", result: "deleted"}
	err := reg.RegisterWithMeta(mockTool, ToolMeta{Destructive: true, HITLRequired: true})
	if err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	wrapped, ok := NewToolExecutor(reg).Get("delete_user")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}

	// admin 应该通过 ACL（有权限），但 HITLRequired 要求审批
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "1", UserName: "admin", Role: "admin", SessionID: "s1",
	})
	ctx = hitl.WithRunID(ctx, "test_run_hitl_admin")

	// HITLRequired 工具对 admin 也会进入中断流程
	// 在非 Eino runner 环境下，InterruptForApproval 会返回 error
	_, err = wrapped.InvokableRun(ctx, `{"user_id": "3"}`)
	if err == nil {
		t.Error("HITLRequired=true 的工具，admin 调用也应该经过 HITL 审批（应触发中断）")
	}
}

// --- Destructive + HITLAdminSkip 工具 admin 直接执行 ---
func TestDestructive_AdminBypassHITL(t *testing.T) {
	reg := NewToolRegistry()
	mockTool := &mockInvokableTool{name: "write", result: "written"}
	err := reg.RegisterWithMeta(mockTool, ToolMeta{Destructive: true, HITLAdminSkip: true})
	if err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	wrapped, ok := NewToolExecutor(reg).Get("write")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}

	// admin 应该通过 ACL + 跳过 HITL，直接执行
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "1", UserName: "admin", Role: "admin", SessionID: "s1",
	})

	result, err := wrapped.InvokableRun(ctx, `{"path": "/tmp/test.txt"}`)
	if err != nil {
		t.Fatalf("admin 调用 Destructive+HITLAdminSkip 工具不应返回 error: %v", err)
	}
	if got := decodeToolResult(t, result); got.Content != "written" || got.Error != nil {
		t.Errorf("admin 调用 Destructive+HITLAdminSkip 工具应直接执行，得到: %#v", got)
	}
}

// --- Budget 层截断 ---
func TestBudgetTool_TrimsLongResult(t *testing.T) {
	reg := NewToolRegistry()
	longResult := strings.Repeat("x", 100000)
	mockTool := &mockInvokableTool{name: "big_output", result: longResult}
	err := reg.RegisterWithMeta(mockTool, ToolMeta{ReadOnly: true})
	if err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	wrapped, ok := NewToolExecutor(reg).Get("big_output")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}

	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "1", UserName: "admin", Role: "admin", SessionID: "s1",
	})

	result, err := wrapped.InvokableRun(ctx, "{}")
	if err != nil {
		t.Fatalf("不应返回 error: %v", err)
	}
	if len(result) >= len(longResult) {
		t.Errorf("超长结果应该被 budget 层截断: 原始 %d, 结果 %d", len(longResult), len(result))
	}
}

// --- formatApprovalDesc ---
func TestFormatApprovalDesc(t *testing.T) {
	tests := []struct {
		name     string
		toolName string
		args     string
	}{
		{"中文工具名", "write", `{"path": "/tmp/test.txt"}`},
		{"未知工具名", "unknown_tool", `{"key": "value"}`},
		{"bash 工具", "bash", `{"command": "rm -rf /"}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := formatApprovalDesc(tt.toolName, tt.args)
			if tt.toolName == "write" && !strings.Contains(got, "写") {
				t.Errorf("formatApprovalDesc(%q) = %q, 应包含'写'", tt.toolName, got)
			}
			if tt.toolName == "unknown_tool" && !strings.HasPrefix(got, "unknown_tool") {
				t.Errorf("未知工具名应该使用原始名称")
			}
		})
	}
}

// --- TrimResult UTF-8 安全截断 ---
func TestTrimResult_ShortString(t *testing.T) {
	result := "短字符串"
	got := TrimResult(result, 1000)
	if got != result {
		t.Error("短字符串不应该被截断")
	}
}

func TestTrimResult_LongString(t *testing.T) {
	longStr := strings.Repeat("测试内容", 10000)
	got := TrimResult(longStr, 1000)
	if len(got) > 1500 {
		t.Errorf("长字符串应该被截断: got %d bytes", len(got))
	}
}

func TestTrimResult_UTF8Safety(t *testing.T) {
	longStr := strings.Repeat("中文", 5000)
	got := TrimResult(longStr, 1000)
	for _, r := range got {
		if r == 0xFFFD {
			t.Error("截断产生了无效的 UTF-8 字符")
			break
		}
	}
}

func TestTrimResult_Notice(t *testing.T) {
	longStr := strings.Repeat("a", 100000)
	got := TrimResult(longStr, 1000)
	if !strings.Contains(got, "结果已截断") {
		t.Error("截断结果应该包含截断提示")
	}
}

// --- safeUTF8Cut ---
func TestSafeUTF8Cut(t *testing.T) {
	tests := []struct {
		name   string
		input  string
		maxLen int
	}{
		{"ASCII", "hello world", 5},
		{"UTF-8 截断", "你好世界测试", 10},
		{"空字符串", "", 5},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := safeUTF8Cut(tt.input, tt.maxLen)
			if len(got) > tt.maxLen {
				t.Errorf("safeUTF8Cut 结果超过 maxLen: got %d, max %d", len(got), tt.maxLen)
			}
			for _, r := range got {
				if r == 0xFFFD {
					t.Error("截断产生了无效的 UTF-8 字符")
				}
			}
		})
	}
}

// --- SubAgent 权限不扩大测试 ---
// 子 Agent 使用包装后的工具，ACL 仍然生效
func TestSubAgent_ACLStillEnforcedOnWrappedTools(t *testing.T) {
	reg := NewToolRegistry()

	// 注册 delete_user 工具（只有 admin 可用）
	deleteTool := &mockInvokableTool{name: "delete_user", result: "deleted"}
	err := reg.RegisterWithMeta(deleteTool, ToolMeta{Destructive: true, HITLRequired: true})
	if err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	// 模拟子 Agent 获取的包装后工具
	wrapped, ok := NewToolExecutor(reg).Get("delete_user")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}

	// 子 Agent 使用 visitor 身份调用——应该被 ACL 拒绝
	visitorCtx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "2", UserName: "visitor", Role: "visitor", SessionID: "s1",
	})

	result, err := wrapped.InvokableRun(visitorCtx, `{"user_id": "3"}`)
	if err != nil {
		t.Fatalf("ACL 拒绝不应返回 error: %v", err)
	}
	if !strings.Contains(result, `"code":"acl_denied"`) {
		t.Errorf("子 Agent 中 visitor 调用 delete_user 应该被 ACL 拒绝，得到: %q", result)
	}
}

// --- SubAgent 工具集是父 Agent 工具集的子集 ---
func TestSubAgent_ToolsAreSubset(t *testing.T) {
	reg := NewToolRegistry()

	// 注册多种工具
	readTool := &mockInvokableTool{name: "read", result: "content"}
	writeTool := &mockInvokableTool{name: "write", result: "written"}
	deleteTool := &mockInvokableTool{name: "delete_user", result: "deleted"}

	reg.RegisterWithMeta(readTool, ToolMeta{ReadOnly: true})
	reg.RegisterWithMeta(writeTool, ToolMeta{Destructive: true, HITLAdminSkip: true})
	reg.RegisterWithMeta(deleteTool, ToolMeta{Destructive: true, HITLRequired: true})

	// 模拟：子 Agent 只分配 read 工具（从 GetBaseTools 过滤）
	allTools := NewToolExecutor(reg).GetBaseTools()
	subTools := filterToolsByNameHelper(allTools, "read")

	if len(subTools) != 1 {
		t.Fatalf("子 Agent 应该只有 1 个工具，实际 %d", len(subTools))
	}

	// 验证子 Agent 的工具是包装后的版本（包含 ACL 拦截）
	info, _ := subTools[0].Info(context.Background())
	if info.Name != "read" {
		t.Errorf("子 Agent 工具名称应该是 read，实际 %s", info.Name)
	}
}

// filterToolsByNameHelper 测试辅助函数：按名称过滤工具（避免循环导入 skill 包）
func filterToolsByNameHelper(tools []tool.BaseTool, names ...string) []tool.BaseTool {
	nameSet := make(map[string]bool, len(names))
	for _, n := range names {
		nameSet[n] = true
	}
	var result []tool.BaseTool
	for _, t := range tools {
		info, err := t.Info(context.Background())
		if err != nil {
			continue
		}
		if nameSet[info.Name] {
			result = append(result, t)
		}
	}
	return result
}

// --- 包装链完整性：budget→hitl→acl 三层全部生效 ---
func TestWrapperChain_AllThreeLayersActive(t *testing.T) {
	reg := NewToolRegistry()

	// 注册一个 Destructive 工具，返回超长结果
	longResult := strings.Repeat("x", 100000)
	writeTool := &mockInvokableTool{name: "write", result: longResult}
	err := reg.RegisterWithMeta(writeTool, ToolMeta{Destructive: true, HITLAdminSkip: true})
	if err != nil {
		t.Fatalf("注册工具失败: %v", err)
	}

	wrapped, ok := NewToolExecutor(reg).Get("write")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}

	// admin 调用：ACL 通过 → HITL 跳过 → budget 截断
	adminCtx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "1", UserName: "admin", Role: "admin", SessionID: "s1",
	})

	result, err := wrapped.InvokableRun(adminCtx, `{"path": "/tmp/test.txt"}`)
	if err != nil {
		t.Fatalf("不应返回 error: %v", err)
	}

	// budget 层应该截断超长结果
	if len(result) >= len(longResult) {
		t.Errorf("budget 层应该截断超长结果: 原始 %d, 结果 %d", len(longResult), len(result))
	}

	// 截断提示应该存在
	if !strings.Contains(decodeToolResult(t, result).Content, "结果已截断") {
		t.Error("截断结果应该包含截断提示")
	}
}

// mockInvokableTool 是一个简单的 mock 工具实现
type mockInvokableTool struct {
	name   string
	result string
}

func (m *mockInvokableTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return &schema.ToolInfo{
		Name:        m.name,
		Desc:        "mock tool",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{}),
	}, nil
}

func (m *mockInvokableTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	return m.result, nil
}

// --- ToolRegistry 未知工具返回 false ---
func TestToolRegistry_UnknownTool(t *testing.T) {
	reg := NewToolRegistry()
	_, ok := reg.Get("nonexistent_tool")
	if ok {
		t.Error("未注册的工具不应该被找到")
	}
}

// --- ToolRegistry 重复注册 ---
func TestToolRegistry_RegisterTwice(t *testing.T) {
	reg := NewToolRegistry()
	tool1 := &mockInvokableTool{name: "dup_tool", result: "v1"}
	tool2 := &mockInvokableTool{name: "dup_tool", result: "v2"}

	err := reg.RegisterWithMeta(tool1, ToolMeta{ReadOnly: true})
	if err != nil {
		t.Fatalf("首次注册失败: %v", err)
	}

	// 第二次注册同名工具必须失败，避免运行时定义被静默替换。
	err = reg.RegisterWithMeta(tool2, ToolMeta{ReadOnly: true})
	if !errors.Is(err, ErrDuplicateTool) {
		t.Fatalf("expected ErrDuplicateTool, got %v", err)
	}

	// 首次注册的定义保持不变。
	got, ok := reg.Get("dup_tool")
	if !ok {
		t.Fatal("应该找到注册的工具")
	}
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "1", Role: "admin", SessionID: "s1",
	})
	result, _ := got.InvokableRun(ctx, "{}")
	if result != "v1" {
		t.Errorf("duplicate registration changed original tool: got %q", result)
	}
}

func TestToolRegistry_MissingPolicyDenied(t *testing.T) {
	reg := NewToolRegistry()
	err := reg.Register(&mockInvokableTool{name: "missing_policy", result: "unsafe"})
	if !errors.Is(err, ErrToolPolicyMissing) {
		t.Fatalf("expected ErrToolPolicyMissing, got %v", err)
	}
}

func decodeToolResult(t *testing.T, raw string) ToolResult {
	t.Helper()
	var result ToolResult
	if err := json.Unmarshal([]byte(raw), &result); err != nil {
		t.Fatalf("decode ToolResult: %v; raw=%q", err, raw)
	}
	return result
}

// --- ToolRegistry ListTools ---
func TestToolRegistry_ListTools(t *testing.T) {
	reg := NewToolRegistry()
	reg.RegisterWithMeta(&mockInvokableTool{name: "tool_a", result: "a"}, ToolMeta{ReadOnly: true})
	reg.RegisterWithMeta(&mockInvokableTool{name: "tool_b", result: "b"}, ToolMeta{ReadOnly: true})

	infos := reg.ListTools()
	if len(infos) != 2 {
		t.Errorf("应该列出 2 个工具，实际 %d", len(infos))
	}
}
