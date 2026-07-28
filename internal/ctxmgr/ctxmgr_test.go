package ctxmgr

import (
	"errors"
	"testing"

	"github.com/cloudwego/eino/schema"
)

type fixedTokenCounter struct {
	perMessage int
}

func (c fixedTokenCounter) CountMessage(*schema.Message) (int, error) {
	return c.perMessage, nil
}

func (c fixedTokenCounter) CountMessages(messages []*schema.Message) (int, error) {
	return len(messages) * c.perMessage, nil
}

// --- System 消息永久保留 ---
func TestTrimByMessageCount_SystemPreserved(t *testing.T) {
	messages := []*schema.Message{
		schema.SystemMessage("系统提示"),
		schema.UserMessage("用户1"),
		schema.AssistantMessage("回复1", nil),
		schema.UserMessage("用户2"),
		schema.AssistantMessage("回复2", nil),
	}

	trimmed := TrimByMessageCount(messages, 2)
	if len(trimmed) == 0 {
		t.Fatal("结果不应该为空")
	}
	if trimmed[0].Role != schema.System {
		t.Error("System 消息应该被保留在开头")
	}
	// 除了 system 消息，还应该保留最近 2 条
	nonSystem := 0
	for _, m := range trimmed {
		if m.Role != schema.System {
			nonSystem++
		}
	}
	if nonSystem > 2 {
		t.Errorf("非 system 消息应该不超过 2 条，实际 %d", nonSystem)
	}
}

func TestTrimByMessageCount_AllPreservedWhenUnderLimit(t *testing.T) {
	messages := []*schema.Message{
		schema.SystemMessage("系统提示"),
		schema.UserMessage("用户1"),
	}
	trimmed := TrimByMessageCount(messages, 10)
	if len(trimmed) != 2 {
		t.Errorf("消息数未超限时应该全部保留: got %d, want 2", len(trimmed))
	}
}

// --- Tool_call 与 tool_result 配对不拆散 ---
func TestTrimByMessageCount_ToolPairing(t *testing.T) {
	messages := []*schema.Message{
		schema.SystemMessage("系统提示"),
		schema.UserMessage("用户1"),
		schema.AssistantMessage("回复1", nil),
		schema.UserMessage("用户2"),
		// 带有 tool_call 的 assistant 消息
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{
				{ID: "tc_1", Function: schema.FunctionCall{Name: "bash", Arguments: `{"command":"ls"}`}},
			},
			Content: "",
		},
		// tool result
		{
			Role:       schema.Tool,
			ToolCallID: "tc_1",
			Content:    "file1.txt\nfile2.txt",
		},
		schema.AssistantMessage("根据文件列表...", nil),
	}

	trimmed := TrimByMessageCount(messages, 3)
	// 验证不会出现孤立的 tool result
	toolResultIDs := map[string]bool{}
	toolCallIDs := map[string]bool{}
	for _, m := range trimmed {
		if m.Role == schema.Tool && m.ToolCallID != "" {
			toolResultIDs[m.ToolCallID] = true
		}
		for _, tc := range m.ToolCalls {
			toolCallIDs[tc.ID] = true
		}
	}
	// 每个 tool result 都应该有对应的 tool_call
	for id := range toolResultIDs {
		if !toolCallIDs[id] {
			t.Errorf("孤立的 tool result: %s（无对应 tool_call）", id)
		}
	}
	// 每个 tool_call 都应该有对应的 tool result
	for id := range toolCallIDs {
		if !toolResultIDs[id] {
			t.Errorf("未完成的 tool_call: %s（无对应 tool result）", id)
		}
	}
}

// --- ensureToolPairing 测试 ---
func TestEnsureToolPairing_RemovesOrphanedToolResult(t *testing.T) {
	msgs := []*schema.Message{
		schema.UserMessage("问题"),
		// 孤立的 tool result（没有前面的 tool_call）
		{
			Role:       schema.Tool,
			ToolCallID: "orphan_1",
			Content:    "orphan result",
		},
		schema.AssistantMessage("回复", nil),
	}

	filtered := ensureToolPairing(msgs)
	for _, m := range filtered {
		if m.Role == schema.Tool && m.ToolCallID == "orphan_1" {
			t.Error("孤立的 tool result 应该被移除")
		}
	}
}

// --- Token 计数器 ---
func TestEstimatingTokenCounter_ASCII(t *testing.T) {
	counter := NewEstimatingTokenCounter()
	msg := schema.UserMessage("Hello, world!")
	count, err := counter.CountMessage(msg)
	if err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if count <= 0 {
		t.Error("token 计数应该大于 0")
	}
}

func TestEstimatingTokenCounter_CJK(t *testing.T) {
	counter := NewEstimatingTokenCounter()
	msg := schema.UserMessage("你好世界")
	count, err := counter.CountMessage(msg)
	if err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if count <= 0 {
		t.Error("CJK token 计数应该大于 0")
	}
}

func TestEstimatingTokenCounter_Mixed(t *testing.T) {
	counter := NewEstimatingTokenCounter()
	msg := schema.UserMessage("Hello 你好 World 世界")
	count, err := counter.CountMessage(msg)
	if err != nil {
		t.Fatalf("计数失败: %v", err)
	}
	if count <= 0 {
		t.Error("混合文本 token 计数应该大于 0")
	}
}

func TestEstimatingTokenCounter_CJKMoreTokensThanASCII(t *testing.T) {
	counter := NewEstimatingTokenCounter()
	// CJK 文本应该比等长 ASCII 文本消耗更多 token
	cjkMsg := schema.UserMessage("你好你好你好你好你好你好你好你好你好你好")
	asciiMsg := schema.UserMessage("aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa")
	cjkCount, _ := counter.CountMessage(cjkMsg)
	asciiCount, _ := counter.CountMessage(asciiMsg)
	if cjkCount <= asciiCount {
		t.Errorf("CJK 文本应该消耗更多 token: CJK=%d, ASCII=%d", cjkCount, asciiCount)
	}
}

// --- Token trimming ---
func TestTrimByTokenCount(t *testing.T) {
	counter := NewEstimatingTokenCounter()
	messages := []*schema.Message{
		schema.SystemMessage("系统提示"),
		schema.UserMessage("这是第一条用户消息"),
		schema.AssistantMessage("这是第一条助手回复", nil),
		schema.UserMessage("这是第二条用户消息"),
		schema.AssistantMessage("这是第二条助手回复", nil),
	}
	trimmed, err := TrimByTokenCount(messages, 50, counter)
	if err != nil {
		t.Fatalf("裁剪失败: %v", err)
	}
	// System 消息应该保留
	hasSystem := false
	for _, m := range trimmed {
		if m.Role == schema.System {
			hasSystem = true
		}
	}
	if !hasSystem {
		t.Error("System 消息应该被保留")
	}
}

// --- 未超限时也清理孤儿 tool 消息 ---
func TestTrimByMessageCount_OrphanRemovedEvenUnderLimit(t *testing.T) {
	messages := []*schema.Message{
		schema.SystemMessage("系统提示"),
		schema.UserMessage("问题"),
		// 孤立的 tool result（没有前面的 tool_call）
		{
			Role:       schema.Tool,
			ToolCallID: "orphan_1",
			Content:    "orphan result",
		},
		schema.AssistantMessage("回复", nil),
	}

	// maxCount=100 远超消息数，但孤立 tool result 应被清理
	trimmed := TrimByMessageCount(messages, 100)
	for _, m := range trimmed {
		if m.Role == schema.Tool && m.ToolCallID == "orphan_1" {
			t.Error("未超限时，孤立的 tool result 也应该被移除")
		}
	}
}

func TestTrimByTokenCount_OrphanRemovedEvenUnderLimit(t *testing.T) {
	counter := NewEstimatingTokenCounter()
	messages := []*schema.Message{
		schema.SystemMessage("系统提示"),
		schema.UserMessage("问题"),
		// 孤立的 tool result（没有前面的 tool_call）
		{
			Role:       schema.Tool,
			ToolCallID: "orphan_2",
			Content:    "orphan result",
		},
		schema.AssistantMessage("回复", nil),
	}

	// maxTokens=10000 远超 token 数，但孤立 tool result 应被清理
	trimmed, err := TrimByTokenCount(messages, 10000, counter)
	if err != nil {
		t.Fatalf("裁剪失败: %v", err)
	}
	for _, m := range trimmed {
		if m.Role == schema.Tool && m.ToolCallID == "orphan_2" {
			t.Error("未超限时，孤立的 tool result 也应该被移除")
		}
	}
}

// --- HITL 残留的 tool_call（无 tool result）也应被清理 ---
func TestEnsureToolPairing_RemovesIncompleteToolCall(t *testing.T) {
	msgs := []*schema.Message{
		schema.UserMessage("问题"),
		// assistant 有 tool_calls 但没有对应的 tool result（HITL 中断后残留）
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{
				{ID: "tc_hitl", Function: schema.FunctionCall{Name: "write", Arguments: `{"path":"test.txt","content":"hello"}`}},
			},
			Content: "",
		},
		schema.AssistantMessage("审批后回复", nil),
	}

	filtered := EnsureToolPairing(msgs)
	for _, m := range filtered {
		if len(m.ToolCalls) > 0 {
			for _, tc := range m.ToolCalls {
				if tc.ID == "tc_hitl" {
					t.Error("没有对应 tool result 的 tool_call 应该被移除（HITL 中断残留清理）")
				}
			}
		}
	}
}

func TestTrimByMessageCount_NegativeBudgetDoesNotPanic(t *testing.T) {
	messages := []*schema.Message{
		schema.SystemMessage("fixed"),
		schema.UserMessage("history"),
	}
	trimmed := TrimByMessageCount(messages, -1)
	if len(trimmed) != 1 || trimmed[0].Role != schema.System {
		t.Fatalf("negative history budget should retain only system context: %#v", trimmed)
	}
}

func TestTrimByTokenCount_IncludesSystemTokensInBudget(t *testing.T) {
	counter := fixedTokenCounter{perMessage: 10}
	messages := []*schema.Message{
		schema.SystemMessage("fixed"),
		schema.UserMessage("old"),
		schema.AssistantMessage("new", nil),
	}
	trimmed, err := TrimByTokenCount(messages, 20, counter)
	if err != nil {
		t.Fatalf("trim: %v", err)
	}
	if len(trimmed) != 2 {
		t.Fatalf("system tokens must reduce history budget: got %d messages", len(trimmed))
	}
	if trimmed[0].Role != schema.System || trimmed[1].Content != "new" {
		t.Fatalf("expected fixed system plus newest history message, got %#v", trimmed)
	}
}

func TestTrimByTokenCount_FixedContextOverBudgetFails(t *testing.T) {
	_, err := TrimByTokenCount(
		[]*schema.Message{schema.SystemMessage("fixed")},
		9,
		fixedTokenCounter{perMessage: 10},
	)
	if !errors.Is(err, ErrFixedContextOverBudget) {
		t.Fatalf("expected ErrFixedContextOverBudget, got %v", err)
	}
}

func TestTrimByTokenCount_NegativeBudgetFails(t *testing.T) {
	_, err := TrimByTokenCount(nil, -1, fixedTokenCounter{perMessage: 10})
	if !errors.Is(err, ErrInvalidTokenBudget) {
		t.Fatalf("expected ErrInvalidTokenBudget, got %v", err)
	}
}

func TestTrimByTokenCount_ToolCallAndResultsAreAtomic(t *testing.T) {
	messages := []*schema.Message{
		schema.SystemMessage("fixed"),
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{
				{ID: "tc_1", Function: schema.FunctionCall{Name: "calculator", Arguments: `{"expression":"1+1"}`}},
			},
		},
		{Role: schema.Tool, ToolCallID: "tc_1", Content: "2"},
		schema.AssistantMessage("final", nil),
	}
	trimmed, err := TrimByTokenCount(messages, 20, fixedTokenCounter{perMessage: 10})
	if err != nil {
		t.Fatalf("trim: %v", err)
	}
	if len(trimmed) != 2 || trimmed[1].Content != "final" {
		t.Fatalf("tool call/result group must not be split to fill a one-message budget: %#v", trimmed)
	}
}
