package memory_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"

	"basic_agent/internal/memory"
	"basic_agent/internal/store"

	"github.com/cloudwego/eino/schema"
)

func TestInMemoryCheckpointStore_EnforcesOwnerScope(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	checkpoints := memory.NewInMemoryCheckpointStore()
	original := &memory.Checkpoint{
		Messages: []*schema.Message{schema.UserMessage("owner-a secret")},
		State:    map[string]any{"phase": "private"},
	}

	if err := checkpoints.Save(ctx, "owner-a", "shared-thread", original); err != nil {
		t.Fatalf("save owner-a checkpoint: %v", err)
	}

	otherOwner, err := checkpoints.Load(ctx, "owner-b", "shared-thread")
	if err != nil {
		t.Fatalf("load same thread ID under owner-b: %v", err)
	}
	if len(otherOwner.Messages) != 0 {
		t.Fatalf("owner-b read owner-a messages: %#v", otherOwner.Messages)
	}
	if len(otherOwner.State) != 0 {
		t.Fatalf("owner-b read owner-a state: %#v", otherOwner.State)
	}
	if err := checkpoints.Delete(ctx, "owner-b", "shared-thread"); err != nil {
		t.Fatalf("owner-b delete must be an information-hiding no-op: %v", err)
	}

	err = checkpoints.Save(ctx, "owner-b", "shared-thread", &memory.Checkpoint{
		Messages: []*schema.Message{schema.UserMessage("overwrite attempt")},
	})
	if !errors.Is(err, memory.ErrCheckpointOwnerMismatch) {
		t.Fatalf("cross-owner overwrite error = %v, want ErrCheckpointOwnerMismatch", err)
	}

	stillOwned, err := checkpoints.Load(ctx, "owner-a", "shared-thread")
	if err != nil {
		t.Fatalf("reload owner-a checkpoint: %v", err)
	}
	if got := stillOwned.Messages[0].Content; got != "owner-a secret" {
		t.Fatalf("owner-a checkpoint was overwritten: got %q", got)
	}
}

func TestSQLiteCheckpointStore_EnforcesOwnerScope(t *testing.T) {
	t.Parallel()

	db := newCheckpointTestDB(t)
	checkpoints := memory.NewSQLiteCheckpointStore(db)
	ctx := context.Background()

	if err := checkpoints.Save(ctx, "owner-a", "shared-thread", &memory.Checkpoint{
		Messages: []*schema.Message{schema.UserMessage("owner-a secret")},
		State:    map[string]any{"phase": "private"},
	}); err != nil {
		t.Fatalf("save owner-a checkpoint: %v", err)
	}

	otherOwner, err := checkpoints.Load(ctx, "owner-b", "shared-thread")
	if err != nil {
		t.Fatalf("load same thread ID under owner-b: %v", err)
	}
	if len(otherOwner.Messages) != 0 {
		t.Fatalf("owner-b read owner-a messages: %#v", otherOwner.Messages)
	}
	if len(otherOwner.State) != 0 {
		t.Fatalf("owner-b read owner-a state: %#v", otherOwner.State)
	}
	if err := checkpoints.Delete(ctx, "owner-b", "shared-thread"); err != nil {
		t.Fatalf("owner-b delete must be an information-hiding no-op: %v", err)
	}

	err = checkpoints.Save(ctx, "owner-b", "shared-thread", &memory.Checkpoint{
		Messages: []*schema.Message{schema.UserMessage("overwrite attempt")},
	})
	if !errors.Is(err, memory.ErrCheckpointOwnerMismatch) {
		t.Fatalf("cross-owner overwrite error = %v, want ErrCheckpointOwnerMismatch", err)
	}

	stillOwned, err := checkpoints.Load(ctx, "owner-a", "shared-thread")
	if err != nil {
		t.Fatalf("reload owner-a checkpoint: %v", err)
	}
	if got := stillOwned.Messages[0].Content; got != "owner-a secret" {
		t.Fatalf("owner-a checkpoint was overwritten: got %q", got)
	}
}

func TestInMemoryCheckpointStore_ReturnsDeepCopies(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	checkpoints := memory.NewInMemoryCheckpointStore()
	input := &memory.Checkpoint{
		Messages: []*schema.Message{schema.UserMessage("original")},
		State: map[string]any{
			"nested": map[string]any{"value": "original"},
		},
	}

	if err := checkpoints.Save(ctx, "owner-a", "thread-a", input); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}
	input.Messages[0].Content = "mutated input"
	input.State["nested"].(map[string]any)["value"] = "mutated input"

	first, err := checkpoints.Load(ctx, "owner-a", "thread-a")
	if err != nil {
		t.Fatalf("first load: %v", err)
	}
	if got := first.Messages[0].Content; got != "original" {
		t.Fatalf("stored message shares input pointer: got %q", got)
	}
	if got := first.State["nested"].(map[string]any)["value"]; got != "original" {
		t.Fatalf("stored state shares input pointer: got %#v", got)
	}

	first.Messages[0].Content = "mutated load"
	first.State["nested"].(map[string]any)["value"] = "mutated load"
	second, err := checkpoints.Load(ctx, "owner-a", "thread-a")
	if err != nil {
		t.Fatalf("second load: %v", err)
	}
	if got := second.Messages[0].Content; got != "original" {
		t.Fatalf("loads share message pointers: got %q", got)
	}
	if got := second.State["nested"].(map[string]any)["value"]; got != "original" {
		t.Fatalf("loads share state pointers: got %#v", got)
	}
}

func TestSQLiteCheckpointStore_PersistsWholeCheckpoint(t *testing.T) {
	t.Parallel()

	db := newCheckpointTestDB(t)
	checkpoints := memory.NewSQLiteCheckpointStore(db)
	ctx := context.Background()
	input := &memory.Checkpoint{
		Status:   "waiting",
		Messages: []*schema.Message{schema.UserMessage("question")},
		State: map[string]any{
			"phase":  "tool",
			"nested": map[string]any{"approved": false},
		},
	}

	if err := checkpoints.Save(ctx, "owner-a", "thread-a", input); err != nil {
		t.Fatalf("save checkpoint: %v", err)
	}
	got, err := checkpoints.Load(ctx, "owner-a", "thread-a")
	if err != nil {
		t.Fatalf("load checkpoint: %v", err)
	}

	if got.OwnerID != "owner-a" || got.ThreadID != "thread-a" {
		t.Fatalf("loaded scope = (%q, %q), want (owner-a, thread-a)", got.OwnerID, got.ThreadID)
	}
	if got.CreatedAt == 0 || got.UpdatedAt == 0 {
		t.Fatalf("timestamps were not populated: created=%d updated=%d", got.CreatedAt, got.UpdatedAt)
	}
	if got.Status != "waiting" {
		t.Fatalf("status = %q, want waiting", got.Status)
	}
	if len(got.Messages) != 1 || got.Messages[0].Content != "question" {
		t.Fatalf("messages were not persisted: %#v", got.Messages)
	}
	if got.State["phase"] != "tool" {
		t.Fatalf("state was not persisted: %#v", got.State)
	}
	nested, ok := got.State["nested"].(map[string]any)
	if !ok || nested["approved"] != false {
		t.Fatalf("nested state was not persisted: %#v", got.State["nested"])
	}
}

func TestSQLiteCheckpointStore_CorruptJSONReturnsError(t *testing.T) {
	t.Parallel()

	db := newCheckpointTestDB(t)
	ctx := context.Background()
	_, err := db.ExecContext(ctx, `
		INSERT INTO threads (id, user_id, title, pinned, checkpoint_json, created_at, updated_at)
		VALUES (?, ?, 'corrupt', 0, ?, 1, 1)
	`, "thread-a", "owner-a", "{not-json")
	if err != nil {
		t.Fatalf("insert corrupt checkpoint fixture: %v", err)
	}

	_, err = memory.NewSQLiteCheckpointStore(db).Load(ctx, "owner-a", "thread-a")
	if err == nil {
		t.Fatal("corrupt checkpoint JSON was silently accepted")
	}
}

func TestSQLiteCheckpointStore_LoadsLegacyMessageArray(t *testing.T) {
	t.Parallel()

	db := newCheckpointTestDB(t)
	ctx := context.Background()
	legacyMessages := `[{"role":"user","content":"legacy message"}]`
	_, err := db.ExecContext(ctx, `
		INSERT INTO threads (id, user_id, title, pinned, checkpoint_json, created_at, updated_at)
		VALUES (?, ?, 'legacy', 0, ?, 10, 20)
	`, "thread-a", "owner-a", legacyMessages)
	if err != nil {
		t.Fatalf("insert legacy checkpoint fixture: %v", err)
	}

	got, err := memory.NewSQLiteCheckpointStore(db).Load(ctx, "owner-a", "thread-a")
	if err != nil {
		t.Fatalf("load legacy checkpoint: %v", err)
	}
	if len(got.Messages) != 1 || got.Messages[0].Content != "legacy message" {
		t.Fatalf("legacy messages were not recovered: %#v", got.Messages)
	}
	if got.OwnerID != "owner-a" || got.ThreadID != "thread-a" {
		t.Fatalf("legacy scope was not populated: %#v", got)
	}
	if got.CreatedAt != 10 || got.UpdatedAt != 20 {
		t.Fatalf("legacy timestamps = (%d, %d), want (10, 20)", got.CreatedAt, got.UpdatedAt)
	}
}

func TestCheckpointStore_RejectsMissingScope(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	checkpoints := memory.NewInMemoryCheckpointStore()
	cp := &memory.Checkpoint{}

	if err := checkpoints.Save(ctx, "", "thread-a", cp); !errors.Is(err, memory.ErrInvalidCheckpointScope) {
		t.Fatalf("empty owner error = %v, want ErrInvalidCheckpointScope", err)
	}
	if _, err := checkpoints.Load(ctx, "owner-a", ""); !errors.Is(err, memory.ErrInvalidCheckpointScope) {
		t.Fatalf("empty thread error = %v, want ErrInvalidCheckpointScope", err)
	}
	if err := checkpoints.Delete(ctx, "", "thread-a"); !errors.Is(err, memory.ErrInvalidCheckpointScope) {
		t.Fatalf("empty owner delete error = %v, want ErrInvalidCheckpointScope", err)
	}
}

func TestSQLiteCheckpointStore_PreservesToolMessages(t *testing.T) {
	t.Parallel()

	db := newCheckpointTestDB(t)
	checkpoints := memory.NewSQLiteCheckpointStore(db)
	ctx := context.Background()

	// 模拟一次 ReAct 循环产生的完整消息序列：
	// 用户消息 → 助手发起 tool_call → 工具返回 tool_result → 助手最终回答
	messages := []*schema.Message{
		schema.UserMessage("读取 config.go 的内容"),
		{
			Role:    schema.Assistant,
			Content: "",
			ToolCalls: []schema.ToolCall{
				{
					ID:   "call_abc123",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "read",
						Arguments: `{"path":"/project/config.go"}`,
					},
				},
			},
		},
		{
			Role:      schema.Tool,
			Content:   "package main\n\nfunc main() {}",
			ToolCallID: "call_abc123",
			ToolName:  "read",
		},
		schema.AssistantMessage("该文件包含一个简单的 main 函数。", nil),
	}

	input := &memory.Checkpoint{Messages: messages}
	if err := checkpoints.Save(ctx, "owner-a", "thread-tool", input); err != nil {
		t.Fatalf("save checkpoint with tool messages: %v", err)
	}

	got, err := checkpoints.Load(ctx, "owner-a", "thread-tool")
	if err != nil {
		t.Fatalf("load checkpoint with tool messages: %v", err)
	}

	if len(got.Messages) != 4 {
		t.Fatalf("message count = %d, want 4", len(got.Messages))
	}

	// 验证第 2 条消息：助手 tool_call
	toolCallMsg := got.Messages[1]
	if toolCallMsg.Role != schema.Assistant {
		t.Fatalf("tool_call msg role = %q, want assistant", toolCallMsg.Role)
	}
	if len(toolCallMsg.ToolCalls) != 1 {
		t.Fatalf("tool_call count = %d, want 1", len(toolCallMsg.ToolCalls))
	}
	tc := toolCallMsg.ToolCalls[0]
	if tc.ID != "call_abc123" {
		t.Errorf("tool call ID = %q, want call_abc123", tc.ID)
	}
	if tc.Function.Name != "read" {
		t.Errorf("tool call function name = %q, want read", tc.Function.Name)
	}
	if tc.Function.Arguments != `{"path":"/project/config.go"}` {
		t.Errorf("tool call arguments = %q, want original args", tc.Function.Arguments)
	}

	// 验证第 3 条消息：tool_result
	toolResultMsg := got.Messages[2]
	if toolResultMsg.Role != schema.Tool {
		t.Fatalf("tool_result msg role = %q, want tool", toolResultMsg.Role)
	}
	if toolResultMsg.ToolCallID != "call_abc123" {
		t.Errorf("tool result ToolCallID = %q, want call_abc123", toolResultMsg.ToolCallID)
	}
	if toolResultMsg.ToolName != "read" {
		t.Errorf("tool result ToolName = %q, want read", toolResultMsg.ToolName)
	}
	if toolResultMsg.Content != "package main\n\nfunc main() {}" {
		t.Errorf("tool result content = %q, want original content", toolResultMsg.Content)
	}

	// 验证第 4 条消息：助手最终回答
	finalMsg := got.Messages[3]
	if finalMsg.Role != schema.Assistant {
		t.Fatalf("final msg role = %q, want assistant", finalMsg.Role)
	}
	if finalMsg.Content != "该文件包含一个简单的 main 函数。" {
		t.Errorf("final msg content = %q, want original content", finalMsg.Content)
	}
	if len(finalMsg.ToolCalls) != 0 {
		t.Errorf("final msg tool_calls should be empty, got %d", len(finalMsg.ToolCalls))
	}
}

func TestInMemoryCheckpointStore_PreservesToolMessages(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	checkpoints := memory.NewInMemoryCheckpointStore()

	messages := []*schema.Message{
		schema.UserMessage("读取 config.go 的内容"),
		{
			Role:    schema.Assistant,
			Content: "",
			ToolCalls: []schema.ToolCall{
				{
					ID:   "call_xyz789",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "read",
						Arguments: `{"path":"/app/main.go"}`,
					},
				},
			},
		},
		{
			Role:       schema.Tool,
			Content:    "package main",
			ToolCallID: "call_xyz789",
			ToolName:   "read",
		},
		schema.AssistantMessage("文件内容已读取。", nil),
	}

	input := &memory.Checkpoint{Messages: messages}
	if err := checkpoints.Save(ctx, "user-1", "thread-1", input); err != nil {
		t.Fatalf("save: %v", err)
	}

	got, err := checkpoints.Load(ctx, "user-1", "thread-1")
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if len(got.Messages) != 4 {
		t.Fatalf("message count = %d, want 4", len(got.Messages))
	}
	if len(got.Messages[1].ToolCalls) != 1 {
		t.Fatalf("tool_call count = %d, want 1", len(got.Messages[1].ToolCalls))
	}
	if got.Messages[1].ToolCalls[0].ID != "call_xyz789" {
		t.Errorf("tool call ID = %q, want call_xyz789", got.Messages[1].ToolCalls[0].ID)
	}
	if got.Messages[2].ToolCallID != "call_xyz789" {
		t.Errorf("tool result ToolCallID = %q, want call_xyz789", got.Messages[2].ToolCallID)
	}
	if got.Messages[2].ToolName != "read" {
		t.Errorf("tool result ToolName = %q, want read", got.Messages[2].ToolName)
	}
}

func newCheckpointTestDB(t *testing.T) *sql.DB {
	t.Helper()

	db, err := store.InitDB(filepath.Join(t.TempDir(), "checkpoint.db"))
	if err != nil {
		t.Fatalf("initialize checkpoint test database: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("close checkpoint test database: %v", err)
		}
	})
	return db
}
