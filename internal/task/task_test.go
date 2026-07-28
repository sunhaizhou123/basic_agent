package task

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func newSQLiteTestStore(t *testing.T) *SQLiteTaskStore {
	t.Helper()
	dbPath := fmt.Sprintf("file:task-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS tasks (
		id          TEXT PRIMARY KEY,
		subject     TEXT NOT NULL DEFAULT '',
		description TEXT NOT NULL DEFAULT '',
		status      TEXT NOT NULL DEFAULT 'pending',
		owner       TEXT NOT NULL DEFAULT '',
		active_form TEXT NOT NULL DEFAULT '',
		metadata    TEXT NOT NULL DEFAULT '{}',
		blocked_by  TEXT NOT NULL DEFAULT '[]',
		blocks      TEXT NOT NULL DEFAULT '[]',
		created_at  INTEGER NOT NULL DEFAULT 0,
		updated_at  INTEGER NOT NULL DEFAULT 0,
		user_id     TEXT NOT NULL DEFAULT ''
	)`); err != nil {
		t.Fatalf("create tasks table: %v", err)
	}
	return NewSQLiteTaskStore(db)
}

// --- InMemory tests ---

func TestInMemoryTaskStore_Create(t *testing.T) {
	s := NewInMemoryTaskStore()
	task := &Task{
		Subject:     "测试任务",
		Description: "这是一个测试",
		UserID:      "user1",
	}
	err := s.Create(context.Background(), task)
	if err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}
	if task.ID == "" {
		t.Error("ID 应该被自动设置")
	}
	if task.Status != "pending" {
		t.Errorf("默认状态应该是 pending，实际 %q", task.Status)
	}
}

func TestInMemoryTaskStore_Get(t *testing.T) {
	s := NewInMemoryTaskStore()
	task := &Task{Subject: "测试", UserID: "user1"}
	s.Create(context.Background(), task)

	got, err := s.Get(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("获取任务失败: %v", err)
	}
	if got.Subject != "测试" {
		t.Errorf("Subject 不匹配: got %q", got.Subject)
	}
}

func TestInMemoryTaskStore_Get_NotFound(t *testing.T) {
	s := NewInMemoryTaskStore()
	_, err := s.Get(context.Background(), "nonexistent")
	if err == nil {
		t.Error("不存在的任务应该返回错误")
	}
}

func TestInMemoryTaskStore_List_UserFilter(t *testing.T) {
	s := NewInMemoryTaskStore()
	s.Create(context.Background(), &Task{Subject: "u1任务1", UserID: "user1"})
	s.Create(context.Background(), &Task{Subject: "u1任务2", UserID: "user1"})
	s.Create(context.Background(), &Task{Subject: "u2任务", UserID: "user2"})

	user1Tasks := s.List(context.Background(), "user1")
	if len(user1Tasks) != 2 {
		t.Errorf("user1 应该有 2 个任务，实际 %d", len(user1Tasks))
	}

	user2Tasks := s.List(context.Background(), "user2")
	if len(user2Tasks) != 1 {
		t.Errorf("user2 应该有 1 个任务，实际 %d", len(user2Tasks))
	}
}

func TestInMemoryTaskStore_Update(t *testing.T) {
	s := NewInMemoryTaskStore()
	task := &Task{Subject: "原标题", UserID: "user1"}
	s.Create(context.Background(), task)

	task.Subject = "新标题"
	task.Status = "in_progress"
	err := s.Update(context.Background(), task)
	if err != nil {
		t.Fatalf("更新任务失败: %v", err)
	}

	got, _ := s.Get(context.Background(), task.ID)
	if got.Subject != "新标题" {
		t.Errorf("Subject 未更新: got %q", got.Subject)
	}
	if got.Status != "in_progress" {
		t.Errorf("Status 未更新: got %q", got.Status)
	}
}

func TestInMemoryTaskStore_Delete(t *testing.T) {
	s := NewInMemoryTaskStore()
	task := &Task{Subject: "要删除", UserID: "user1"}
	s.Create(context.Background(), task)

	err := s.Delete(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("删除任务失败: %v", err)
	}

	_, err = s.Get(context.Background(), task.ID)
	if err == nil {
		t.Error("删除后获取应该返回错误")
	}
}

func TestInMemoryTaskStore_UserIsolation(t *testing.T) {
	s := NewInMemoryTaskStore()
	s.Create(context.Background(), &Task{Subject: "user1秘密", UserID: "user1"})
	s.Create(context.Background(), &Task{Subject: "user2秘密", UserID: "user2"})

	user1Tasks := s.List(context.Background(), "user1")
	for _, tk := range user1Tasks {
		if tk.UserID != "user1" {
			t.Errorf("user1 不应该看到 user2 的任务: %q", tk.Subject)
		}
	}

	user2Tasks := s.List(context.Background(), "user2")
	for _, tk := range user2Tasks {
		if tk.UserID != "user2" {
			t.Errorf("user2 不应该看到 user1 的任务: %q", tk.Subject)
		}
	}

	allTasks := s.List(context.Background(), "")
	if len(allTasks) < 2 {
		t.Errorf("空 userID 应该返回所有任务，实际 %d", len(allTasks))
	}
}

func TestInMemoryTaskStore_List_EmptyUserID(t *testing.T) {
	s := NewInMemoryTaskStore()
	s.Create(context.Background(), &Task{Subject: "任务1", UserID: "user1"})
	s.Create(context.Background(), &Task{Subject: "任务2", UserID: ""})

	all := s.List(context.Background(), "")
	if len(all) != 2 {
		t.Errorf("空 userID 应该返回所有任务，实际 %d", len(all))
	}
}

// --- SQLite tests ---

func TestSQLiteTaskStore_Create(t *testing.T) {
	s := newSQLiteTestStore(t)
	task := &Task{
		Subject:     "测试任务",
		Description: "这是一个测试",
		UserID:      "user1",
	}
	err := s.Create(context.Background(), task)
	if err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}
	if task.ID == "" {
		t.Error("ID 应该被自动设置")
	}
	if task.Status != "pending" {
		t.Errorf("默认状态应该是 pending，实际 %q", task.Status)
	}
}

func TestSQLiteTaskStore_Get(t *testing.T) {
	s := newSQLiteTestStore(t)
	task := &Task{Subject: "测试", UserID: "user1"}
	s.Create(context.Background(), task)

	got, err := s.Get(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("获取任务失败: %v", err)
	}
	if got.Subject != "测试" {
		t.Errorf("Subject 不匹配: got %q", got.Subject)
	}
}

func TestSQLiteTaskStore_Get_NotFound(t *testing.T) {
	s := newSQLiteTestStore(t)
	_, err := s.Get(context.Background(), "nonexistent")
	if err == nil {
		t.Error("不存在的任务应该返回错误")
	}
}

func TestSQLiteTaskStore_List_UserFilter(t *testing.T) {
	s := newSQLiteTestStore(t)
	s.Create(context.Background(), &Task{Subject: "u1任务1", UserID: "user1"})
	s.Create(context.Background(), &Task{Subject: "u1任务2", UserID: "user1"})
	s.Create(context.Background(), &Task{Subject: "u2任务", UserID: "user2"})

	user1Tasks := s.List(context.Background(), "user1")
	if len(user1Tasks) != 2 {
		t.Errorf("user1 应该有 2 个任务，实际 %d", len(user1Tasks))
	}

	user2Tasks := s.List(context.Background(), "user2")
	if len(user2Tasks) != 1 {
		t.Errorf("user2 应该有 1 个任务，实际 %d", len(user2Tasks))
	}
}

func TestSQLiteTaskStore_Update(t *testing.T) {
	s := newSQLiteTestStore(t)
	task := &Task{Subject: "原标题", UserID: "user1"}
	s.Create(context.Background(), task)

	task.Subject = "新标题"
	task.Status = "in_progress"
	err := s.Update(context.Background(), task)
	if err != nil {
		t.Fatalf("更新任务失败: %v", err)
	}

	got, _ := s.Get(context.Background(), task.ID)
	if got.Subject != "新标题" {
		t.Errorf("Subject 未更新: got %q", got.Subject)
	}
	if got.Status != "in_progress" {
		t.Errorf("Status 未更新: got %q", got.Status)
	}
}

func TestSQLiteTaskStore_Delete(t *testing.T) {
	s := newSQLiteTestStore(t)
	task := &Task{Subject: "要删除", UserID: "user1"}
	s.Create(context.Background(), task)

	err := s.Delete(context.Background(), task.ID)
	if err != nil {
		t.Fatalf("删除任务失败: %v", err)
	}

	_, err = s.Get(context.Background(), task.ID)
	if err == nil {
		t.Error("删除后获取应该返回错误")
	}
}

func TestSQLiteTaskStore_UserIsolation(t *testing.T) {
	s := newSQLiteTestStore(t)
	s.Create(context.Background(), &Task{Subject: "user1秘密", UserID: "user1"})
	s.Create(context.Background(), &Task{Subject: "user2秘密", UserID: "user2"})

	user1Tasks := s.List(context.Background(), "user1")
	for _, tk := range user1Tasks {
		if tk.UserID != "user1" {
			t.Errorf("user1 不应该看到 user2 的任务: %q", tk.Subject)
		}
	}

	user2Tasks := s.List(context.Background(), "user2")
	for _, tk := range user2Tasks {
		if tk.UserID != "user2" {
			t.Errorf("user2 不应该看到 user1 的任务: %q", tk.Subject)
		}
	}

	allTasks := s.List(context.Background(), "")
	if len(allTasks) < 2 {
		t.Errorf("空 userID 应该返回所有任务，实际 %d", len(allTasks))
	}
}

func TestSQLiteTaskStore_List_EmptyUserID(t *testing.T) {
	s := newSQLiteTestStore(t)
	s.Create(context.Background(), &Task{Subject: "任务1", UserID: "user1"})
	s.Create(context.Background(), &Task{Subject: "任务2", UserID: "user2"})

	all := s.List(context.Background(), "")
	if len(all) != 2 {
		t.Errorf("空 userID 应该返回所有任务，实际 %d", len(all))
	}
}
