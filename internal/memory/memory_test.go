package memory

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"basic_agent/internal/store"

	"github.com/cloudwego/eino/schema"
)

// --- 短期记忆隔离（按 threadID）---
func TestInMemoryCheckpointStore_SaveAndLoad(t *testing.T) {
	store := NewInMemoryCheckpointStore()
	ctx := context.Background()

	cp := &Checkpoint{
		OwnerID:  "user1",
		ThreadID: "thread_1",
		Messages: []*schema.Message{
			schema.UserMessage("你好"),
			schema.AssistantMessage("你好！有什么可以帮你的？", nil),
		},
		State: map[string]any{},
	}

	err := store.Save(ctx, "user1", "thread_1", cp)
	if err != nil {
		t.Fatalf("保存检查点失败: %v", err)
	}

	got, err := store.Load(ctx, "user1", "thread_1")
	if err != nil {
		t.Fatalf("加载检查点失败: %v", err)
	}
	if got.ThreadID != "thread_1" {
		t.Errorf("ThreadID 不匹配: got %q, want %q", got.ThreadID, "thread_1")
	}
	if len(got.Messages) != 2 {
		t.Errorf("消息数量不匹配: got %d, want 2", len(got.Messages))
	}
}

func TestInMemoryCheckpointStore_DifferentThreads(t *testing.T) {
	store := NewInMemoryCheckpointStore()
	ctx := context.Background()

	cp1 := &Checkpoint{ThreadID: "thread_1", Messages: []*schema.Message{schema.UserMessage("消息1")}, State: map[string]any{}}
	cp2 := &Checkpoint{ThreadID: "thread_2", Messages: []*schema.Message{schema.UserMessage("消息2")}, State: map[string]any{}}

	store.Save(ctx, "user1", "thread_1", cp1)
	store.Save(ctx, "user1", "thread_2", cp2)

	got1, _ := store.Load(ctx, "user1", "thread_1")
	got2, _ := store.Load(ctx, "user1", "thread_2")

	if got1.Messages[0].Content == got2.Messages[0].Content {
		t.Error("不同线程的消息不应该混在一起")
	}
}

func TestInMemoryCheckpointStore_Delete(t *testing.T) {
	store := NewInMemoryCheckpointStore()
	ctx := context.Background()

	cp := &Checkpoint{ThreadID: "thread_1", Messages: []*schema.Message{}, State: map[string]any{}}
	store.Save(ctx, "user1", "thread_1", cp)

	err := store.Delete(ctx, "user1", "thread_1")
	if err != nil {
		t.Fatalf("删除检查点失败: %v", err)
	}

	got, err := store.Load(ctx, "user1", "thread_1")
	if err != nil {
		t.Fatalf("加载已删除的检查点不应该报错: %v", err)
	}
	if len(got.Messages) != 0 {
		t.Error("已删除的检查点应该返回空消息列表")
	}
}

// --- 长期记忆隔离（按 userID）---
func TestInMemoryMemoryStore_PutAndGet(t *testing.T) {
	store := NewInMemoryMemoryStore()
	ctx := context.Background()

	err := store.Put(ctx, "user1", "preferred_language", "Python")
	if err != nil {
		t.Fatalf("保存记忆失败: %v", err)
	}

	got, err := store.Get(ctx, "user1", "preferred_language")
	if err != nil {
		t.Fatalf("获取记忆失败: %v", err)
	}
	if got != "Python" {
		t.Errorf("记忆值不匹配: got %q, want %q", got, "Python")
	}
}

func TestInMemoryMemoryStore_UserIsolation(t *testing.T) {
	store := NewInMemoryMemoryStore()
	ctx := context.Background()

	store.Put(ctx, "user1", "preferred_language", "Python")
	store.Put(ctx, "user2", "preferred_language", "Go")

	got1, _ := store.Get(ctx, "user1", "preferred_language")
	got2, _ := store.Get(ctx, "user2", "preferred_language")

	if got1 != "Python" {
		t.Errorf("user1 的记忆应该是 Python，实际 %q", got1)
	}
	if got2 != "Go" {
		t.Errorf("user2 的记忆应该是 Go，实际 %q", got2)
	}
}

func TestInMemoryMemoryStore_List(t *testing.T) {
	store := NewInMemoryMemoryStore()
	ctx := context.Background()

	store.Put(ctx, "user1", "lang", "Python")
	store.Put(ctx, "user1", "editor", "Vim")
	store.Put(ctx, "user2", "lang", "Go")

	list1, err := store.List(ctx, "user1")
	if err != nil {
		t.Fatalf("列出记忆失败: %v", err)
	}
	if len(list1) != 2 {
		t.Errorf("user1 应该有 2 条记忆，实际 %d", len(list1))
	}

	list2, _ := store.List(ctx, "user2")
	if len(list2) != 1 {
		t.Errorf("user2 应该有 1 条记忆，实际 %d", len(list2))
	}
}

func TestInMemoryMemoryStore_CrossSession(t *testing.T) {
	store := NewInMemoryMemoryStore()
	ctx := context.Background()

	// 会话 A：保存偏好
	err := store.Put(ctx, "user1", "preferred_language", "Python")
	if err != nil {
		t.Fatalf("会话 A 保存偏好失败: %v", err)
	}

	// 会话 B（不同 thread_id）：可以读取该偏好
	got, err := store.Get(ctx, "user1", "preferred_language")
	if err != nil {
		t.Fatalf("会话 B 读取偏好失败: %v", err)
	}
	if got != "Python" {
		t.Errorf("跨会话应该能读取偏好: got %q, want %q", got, "Python")
	}

	// 没有保存偏好的用户应该返回空
	other, err := store.Get(ctx, "user2", "preferred_language")
	if err != nil {
		t.Fatalf("获取其他用户偏好失败: %v", err)
	}
	if other != "" {
		t.Errorf("未设置偏好的用户应该返回空字符串: got %q", other)
	}
}

func TestInMemoryMemoryStore_Delete(t *testing.T) {
	store := NewInMemoryMemoryStore()
	ctx := context.Background()

	store.Put(ctx, "user1", "key", "value")
	store.Delete(ctx, "user1", "key")

	got, _ := store.Get(ctx, "user1", "key")
	if got != "" {
		t.Error("删除后获取应该返回空字符串")
	}
}

func TestMemoryStoreMissingUserScopeFailsClosed(t *testing.T) {
	store := NewInMemoryMemoryStore()
	if err := store.Put(context.Background(), "", "key", "value"); !errors.Is(err, ErrInvalidMemoryScope) {
		t.Fatalf("missing memory scope error = %v, want %v", err, ErrInvalidMemoryScope)
	}
	if _, err := store.List(context.Background(), ""); !errors.Is(err, ErrInvalidMemoryScope) {
		t.Fatalf("missing memory list scope error = %v, want %v", err, ErrInvalidMemoryScope)
	}
}

func TestSQLiteMemoryStoreIsolatesUsers(t *testing.T) {
	db, err := store.InitDB(filepath.Join(t.TempDir(), "memory.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	memoryStore := NewSQLiteMemoryStore(db)
	ctx := context.Background()
	if err := memoryStore.Put(ctx, "user-a", "language", "Go"); err != nil {
		t.Fatal(err)
	}
	if err := memoryStore.Put(ctx, "user-b", "language", "Python"); err != nil {
		t.Fatal(err)
	}
	gotA, err := memoryStore.Get(ctx, "user-a", "language")
	if err != nil || gotA != "Go" {
		t.Fatalf("user-a memory = %q, err=%v", gotA, err)
	}
	gotB, err := memoryStore.Get(ctx, "user-b", "language")
	if err != nil || gotB != "Python" {
		t.Fatalf("user-b memory = %q, err=%v", gotB, err)
	}
}
