package cron

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// Job 定时任务
type Job struct {
	ID        string `json:"id"`
	Cron      string `json:"cron"`
	Prompt    string `json:"prompt"`
	Recurring bool   `json:"recurring"`
	Durable   bool   `json:"durable"`
	UserID    string `json:"user_id"`
	CreatedAt int64  `json:"created_at"`
}

// Scheduler 定时任务调度器接口（必交付项）
type Scheduler interface {
	// Create 创建定时任务
	Create(ctx context.Context, job *Job) (string, error)
	// Delete 删除定时任务
	Delete(ctx context.Context, jobID string) error
	// DeleteForUser deletes a cron job only if it belongs to the specified user.
	DeleteForUser(ctx context.Context, jobID, userID string) error
	// List 列出所有定时任务（仅限管理用途，面向用户请用 ListByUser）
	List(ctx context.Context) []*Job
	// Get 获取指定定时任务
	Get(ctx context.Context, jobID string) (*Job, error)
	// ListByUser 列出指定用户的定时任务
	ListByUser(ctx context.Context, userID string) []*Job
}

// InMemoryScheduler 内存版定时任务调度器
type InMemoryScheduler struct {
	mu   sync.RWMutex
	jobs map[string]*Job
	seq  atomic.Int64
}

// NewInMemoryScheduler 创建内存版调度器
func NewInMemoryScheduler() *InMemoryScheduler {
	return &InMemoryScheduler{jobs: make(map[string]*Job)}
}

func (s *InMemoryScheduler) Create(_ context.Context, job *Job) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if job.ID == "" {
		job.ID = fmt.Sprintf("cron_%d", s.seq.Add(1))
	}
	job.CreatedAt = time.Now().Unix()
	s.jobs[job.ID] = job
	return job.ID, nil
}

func (s *InMemoryScheduler) Delete(_ context.Context, jobID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.jobs, jobID)
	return nil
}

func (s *InMemoryScheduler) DeleteForUser(_ context.Context, jobID, userID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	j, ok := s.jobs[jobID]
	if !ok || j.UserID != userID {
		return fmt.Errorf("定时任务 %s 不存在或不属于该用户", jobID)
	}
	delete(s.jobs, jobID)
	return nil
}

func (s *InMemoryScheduler) List(_ context.Context) []*Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []*Job
	for _, j := range s.jobs {
		result = append(result, j)
	}
	return result
}

func (s *InMemoryScheduler) Get(_ context.Context, jobID string) (*Job, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	j, ok := s.jobs[jobID]
	if !ok {
		return nil, fmt.Errorf("定时任务 %s 不存在", jobID)
	}
	return j, nil
}

func (s *InMemoryScheduler) ListByUser(_ context.Context, userID string) []*Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []*Job
	for _, j := range s.jobs {
		if j.UserID == userID {
			result = append(result, j)
		}
	}
	return result
}
