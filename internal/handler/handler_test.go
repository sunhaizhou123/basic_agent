package handler

import (
	"context"
	"testing"

	"basic_agent/internal/memory"

	"github.com/cloudwego/eino/schema"
)

func TestIsOwner(t *testing.T) {
	tests := []struct {
		name     string
		threadID string
		userID   string
		want     bool
	}{
		{
			name:     "正常匹配",
			threadID: "1_default",
			userID:   "1",
			want:     true,
		},
		{
			name:     "前缀不匹配（关键 bug 修复）",
			threadID: "10_some_thread",
			userID:   "1",
			want:     false,
		},
		{
			name:     "空 userID",
			threadID: "1_default",
			userID:   "",
			want:     false,
		},
		{
			name:     "threadID 等于 userID",
			threadID: "1",
			userID:   "1",
			want:     false,
		},
		{
			name:     "threadID 短于 userID",
			threadID: "1",
			userID:   "10",
			want:     false,
		},
		{
			name:     "分隔符不是下划线",
			threadID: "1xdefault",
			userID:   "1",
			want:     false,
		},
		{
			name:     "多段分隔",
			threadID: "123_1700000000000",
			userID:   "123",
			want:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := isOwner(tt.threadID, tt.userID)
			if got != tt.want {
				t.Errorf("isOwner(%q, %q) = %v, want %v", tt.threadID, tt.userID, got, tt.want)
			}
		})
	}
}

// --- SaveResumeResult 测试 ---
func TestSaveResumeResult_WithIntermediates(t *testing.T) {
	// 创建 ChatHandler（仅使用 checkpointStore）
	store := memory.NewInMemoryCheckpointStore()
	h := &ChatHandler{
		checkpointStore: store,
	}

	threadID := "1_test"
	ownerID := "1"
	// 先保存一些基础消息到 checkpoint
	cp := &memory.Checkpoint{
		ThreadID: threadID,
		Messages: []*schema.Message{
			schema.UserMessage("问题"),
		},
	}
	if err := store.Save(context.Background(), ownerID, threadID, cp); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}

	// 模拟 HITL 恢复后的中间消息和最终回复
	intermediates := []*schema.Message{
		// tool_call assistant 消息
		{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{
				{ID: "tc_resume_1", Function: schema.FunctionCall{Name: "write", Arguments: `{"path":"test.txt"}`}},
			},
			Content: "",
		},
		// tool result
		{
			Role:       schema.Tool,
			ToolCallID: "tc_resume_1",
			Content:    "文件已写入",
		},
	}
	content := "已将内容写入文件"

	if err := h.SaveResumeResultForOwner(
		context.Background(), ownerID, threadID, content, intermediates,
	); err != nil {
		t.Fatalf("save resume result: %v", err)
	}

	// 加载验证
	loaded, err := store.Load(context.Background(), ownerID, threadID)
	if err != nil {
		t.Fatalf("加载 checkpoint 失败: %v", err)
	}

	// 验证消息顺序：user → assistant(tool_calls) → tool(result) → assistant(final)
	if len(loaded.Messages) != 4 {
		t.Fatalf("消息数量应为 4，实际 %d", len(loaded.Messages))
	}
	if loaded.Messages[0].Role != schema.User {
		t.Error("第一条消息应为 user")
	}
	if loaded.Messages[1].Role != schema.Assistant || len(loaded.Messages[1].ToolCalls) != 1 {
		t.Error("第二条消息应为含 tool_calls 的 assistant")
	}
	if loaded.Messages[2].Role != schema.Tool || loaded.Messages[2].ToolCallID != "tc_resume_1" {
		t.Error("第三条消息应为 tool result")
	}
	if loaded.Messages[3].Role != schema.Assistant || loaded.Messages[3].Content != content {
		t.Error("第四条消息应为最终 assistant 回复")
	}
}

func TestSaveResumeResultForOwner_EmptyScope(t *testing.T) {
	h := &ChatHandler{
		checkpointStore: memory.NewInMemoryCheckpointStore(),
	}
	if err := h.SaveResumeResultForOwner(
		context.Background(), "", "", "content", []*schema.Message{},
	); err == nil {
		t.Fatal("empty checkpoint scope must fail closed")
	}
}
