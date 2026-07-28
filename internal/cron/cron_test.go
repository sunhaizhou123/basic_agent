package cron

import (
	"context"
	"database/sql"
	"fmt"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func newSQLiteTestScheduler(t *testing.T) *SQLiteScheduler {
	t.Helper()
	dbPath := fmt.Sprintf("file:cron-%d?mode=memory&cache=shared", time.Now().UnixNano())
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("open test db: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.Exec(`CREATE TABLE IF NOT EXISTS cron_jobs (
		id         TEXT PRIMARY KEY,
		cron       TEXT NOT NULL DEFAULT '',
		prompt     TEXT NOT NULL DEFAULT '',
		recurring  INTEGER NOT NULL DEFAULT 0,
		durable    INTEGER NOT NULL DEFAULT 0,
		user_id    TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatalf("create cron_jobs table: %v", err)
	}
	return NewSQLiteScheduler(db)
}

// --- InMemory tests ---

func TestInMemoryScheduler_Create(t *testing.T) {
	s := NewInMemoryScheduler()
	job := &Job{
		Cron:      "0 9 * * *",
		Prompt:    "测试提示",
		Recurring: true,
		UserID:    "user1",
	}
	id, err := s.Create(context.Background(), job)
	if err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}
	if id == "" {
		t.Error("应该返回非空 ID")
	}
	if job.ID != id {
		t.Error("job.ID 应该被设置")
	}
}

func TestInMemoryScheduler_Delete(t *testing.T) {
	s := NewInMemoryScheduler()
	job := &Job{Cron: "0 9 * * *", UserID: "user1"}
	id, _ := s.Create(context.Background(), job)

	err := s.Delete(context.Background(), id)
	if err != nil {
		t.Fatalf("删除任务失败: %v", err)
	}

	_, err = s.Get(context.Background(), id)
	if err == nil {
		t.Error("删除后获取应该返回错误")
	}
}

func TestInMemoryScheduler_List(t *testing.T) {
	s := NewInMemoryScheduler()
	s.Create(context.Background(), &Job{Cron: "0 9 * * *", UserID: "user1"})
	s.Create(context.Background(), &Job{Cron: "0 10 * * *", UserID: "user2"})

	all := s.List(context.Background())
	if len(all) != 2 {
		t.Errorf("应该有 2 个任务，实际 %d", len(all))
	}
}

func TestInMemoryScheduler_Get(t *testing.T) {
	s := NewInMemoryScheduler()
	id, _ := s.Create(context.Background(), &Job{Cron: "0 9 * * *", Prompt: "test", UserID: "user1"})

	got, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("获取任务失败: %v", err)
	}
	if got.Prompt != "test" {
		t.Errorf("Prompt 不匹配: got %q", got.Prompt)
	}
}

func TestInMemoryScheduler_Get_NotFound(t *testing.T) {
	s := NewInMemoryScheduler()
	_, err := s.Get(context.Background(), "nonexistent")
	if err == nil {
		t.Error("不存在的任务应该返回错误")
	}
}

func TestInMemoryScheduler_ListByUser(t *testing.T) {
	s := NewInMemoryScheduler()
	s.Create(context.Background(), &Job{Cron: "0 9 * * *", UserID: "user1"})
	s.Create(context.Background(), &Job{Cron: "0 10 * * *", UserID: "user1"})
	s.Create(context.Background(), &Job{Cron: "0 11 * * *", UserID: "user2"})

	user1Jobs := s.ListByUser(context.Background(), "user1")
	if len(user1Jobs) != 2 {
		t.Errorf("user1 应该有 2 个任务，实际 %d", len(user1Jobs))
	}

	user2Jobs := s.ListByUser(context.Background(), "user2")
	if len(user2Jobs) != 1 {
		t.Errorf("user2 应该有 1 个任务，实际 %d", len(user2Jobs))
	}

	emptyJobs := s.ListByUser(context.Background(), "user3")
	if len(emptyJobs) != 0 {
		t.Errorf("user3 应该有 0 个任务，实际 %d", len(emptyJobs))
	}
}

// --- SQLite tests ---

func TestSQLiteScheduler_Create(t *testing.T) {
	s := newSQLiteTestScheduler(t)
	job := &Job{
		Cron:      "0 9 * * *",
		Prompt:    "测试提示",
		Recurring: true,
		UserID:    "user1",
	}
	id, err := s.Create(context.Background(), job)
	if err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}
	if id == "" {
		t.Error("应该返回非空 ID")
	}
	if job.ID != id {
		t.Error("job.ID 应该被设置")
	}
}

func TestSQLiteScheduler_Delete(t *testing.T) {
	s := newSQLiteTestScheduler(t)
	job := &Job{Cron: "0 9 * * *", UserID: "user1"}
	id, _ := s.Create(context.Background(), job)

	err := s.Delete(context.Background(), id)
	if err != nil {
		t.Fatalf("删除任务失败: %v", err)
	}

	_, err = s.Get(context.Background(), id)
	if err == nil {
		t.Error("删除后获取应该返回错误")
	}
}

func TestSQLiteScheduler_List(t *testing.T) {
	s := newSQLiteTestScheduler(t)
	s.Create(context.Background(), &Job{Cron: "0 9 * * *", UserID: "user1"})
	s.Create(context.Background(), &Job{Cron: "0 10 * * *", UserID: "user2"})

	all := s.List(context.Background())
	if len(all) != 2 {
		t.Errorf("应该有 2 个任务，实际 %d", len(all))
	}
}

func TestSQLiteScheduler_Get(t *testing.T) {
	s := newSQLiteTestScheduler(t)
	id, _ := s.Create(context.Background(), &Job{Cron: "0 9 * * *", Prompt: "test", UserID: "user1"})

	got, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("获取任务失败: %v", err)
	}
	if got.Prompt != "test" {
		t.Errorf("Prompt 不匹配: got %q", got.Prompt)
	}
}

func TestSQLiteScheduler_Get_NotFound(t *testing.T) {
	s := newSQLiteTestScheduler(t)
	_, err := s.Get(context.Background(), "nonexistent")
	if err == nil {
		t.Error("不存在的任务应该返回错误")
	}
}

func TestSQLiteScheduler_ListByUser(t *testing.T) {
	s := newSQLiteTestScheduler(t)
	s.Create(context.Background(), &Job{Cron: "0 9 * * *", UserID: "user1"})
	s.Create(context.Background(), &Job{Cron: "0 10 * * *", UserID: "user1"})
	s.Create(context.Background(), &Job{Cron: "0 11 * * *", UserID: "user2"})

	user1Jobs := s.ListByUser(context.Background(), "user1")
	if len(user1Jobs) != 2 {
		t.Errorf("user1 应该有 2 个任务，实际 %d", len(user1Jobs))
	}

	user2Jobs := s.ListByUser(context.Background(), "user2")
	if len(user2Jobs) != 1 {
		t.Errorf("user2 应该有 1 个任务，实际 %d", len(user2Jobs))
	}

	emptyJobs := s.ListByUser(context.Background(), "user3")
	if len(emptyJobs) != 0 {
		t.Errorf("user3 应该有 0 个任务，实际 %d", len(emptyJobs))
	}
}

func TestSQLiteScheduler_DurableFlag(t *testing.T) {
	s := newSQLiteTestScheduler(t)
	job := &Job{
		Cron:      "0 9 * * *",
		Prompt:    "durable job",
		Recurring: true,
		Durable:   true,
		UserID:    "user1",
	}
	id, err := s.Create(context.Background(), job)
	if err != nil {
		t.Fatalf("创建任务失败: %v", err)
	}

	got, err := s.Get(context.Background(), id)
	if err != nil {
		t.Fatalf("获取任务失败: %v", err)
	}
	if !got.Durable {
		t.Error("Durable 标志应该为 true")
	}
	if !got.Recurring {
		t.Error("Recurring 标志应该为 true")
	}
}
