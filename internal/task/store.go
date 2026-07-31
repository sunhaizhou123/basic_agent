package task

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

type executionScopeContextKey struct{}

type ExecutionScope struct {
	ThreadID  string
	ProjectID string
	AgentID   string
}

func WithExecutionScope(ctx context.Context, scope ExecutionScope) context.Context {
	return context.WithValue(ctx, executionScopeContextKey{}, scope)
}

func ExecutionScopeFromContext(ctx context.Context) (ExecutionScope, bool) {
	if ctx == nil {
		return ExecutionScope{}, false
	}
	scope, ok := ctx.Value(executionScopeContextKey{}).(ExecutionScope)
	return scope, ok && scope.ThreadID != ""
}

// Task 任务项
type Task struct {
	ID          string         `json:"id"`
	Subject     string         `json:"subject"`
	Description string         `json:"description"`
	Status      string         `json:"status"` // pending / in_progress / completed / deleted
	Owner       string         `json:"owner,omitempty"`
	ActiveForm  string         `json:"active_form,omitempty"`
	Metadata    map[string]any `json:"metadata,omitempty"`
	BlockedBy   []string       `json:"blocked_by,omitempty"`
	Blocks      []string       `json:"blocks,omitempty"`
	CreatedAt   int64          `json:"created_at"`
	UpdatedAt   int64          `json:"updated_at"`
	UserID      string         `json:"user_id"`
}

// TaskStore 任务存储接口（必交付项）
type TaskStore interface {
	// Create 创建任务
	Create(ctx context.Context, task *Task) error
	// Get 获取任务
	Get(ctx context.Context, taskID string) (*Task, error)
	// List 列出用户的所有任务
	List(ctx context.Context, userID string) []*Task
	// Update 更新任务
	Update(ctx context.Context, task *Task) error
	// Delete 删除任务
	Delete(ctx context.Context, taskID string) error
}

// InMemoryTaskStore 内存版任务存储
type InMemoryTaskStore struct {
	mu          sync.RWMutex
	tasks       map[string]*Task // key: taskID
	seq         atomic.Int64
	onCompleted func(context.Context, *Task)
}

// NewInMemoryTaskStore 创建内存版任务存储
func NewInMemoryTaskStore() *InMemoryTaskStore {
	return &InMemoryTaskStore{
		tasks: make(map[string]*Task),
	}
}

func (s *InMemoryTaskStore) SetCompletionHook(hook func(context.Context, *Task)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.onCompleted = hook
}

func (s *InMemoryTaskStore) Create(_ context.Context, task *Task) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if task.ID == "" {
		task.ID = fmt.Sprintf("task_%d", s.seq.Add(1))
	}
	now := time.Now().Unix()
	task.CreatedAt = now
	task.UpdatedAt = now
	if task.Status == "" {
		task.Status = "pending"
	}
	s.tasks[task.ID] = task
	return nil
}

func (s *InMemoryTaskStore) Get(_ context.Context, taskID string) (*Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tasks[taskID]
	if !ok {
		return nil, fmt.Errorf("任务 %s 不存在", taskID)
	}
	return t, nil
}

func (s *InMemoryTaskStore) List(_ context.Context, userID string) []*Task {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var result []*Task
	for _, t := range s.tasks {
		if userID == "" || t.UserID == userID {
			result = append(result, t)
		}
	}
	return result
}

func (s *InMemoryTaskStore) Update(ctx context.Context, task *Task) error {
	s.mu.Lock()
	previous, ok := s.tasks[task.ID]
	if !ok {
		s.mu.Unlock()
		return fmt.Errorf("任务 %s 不存在", task.ID)
	}
	task.UpdatedAt = time.Now().Unix()
	s.tasks[task.ID] = task
	hook := s.onCompleted
	shouldNotify := previous.Status != "completed" && task.Status == "completed"
	copy := *task
	s.mu.Unlock()
	if shouldNotify && hook != nil {
		go hook(context.WithoutCancel(ctx), &copy)
	}
	return nil
}

func (s *InMemoryTaskStore) Delete(_ context.Context, taskID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.tasks, taskID)
	return nil
}
