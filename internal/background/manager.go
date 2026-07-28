package background

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Task 后台任务
type Task struct {
	ID      string
	Command string
	Status  string // running / completed / failed
	Output  string
	WorkDir string
	Cancel  context.CancelFunc
	Started time.Time
	UserID  string
}

// Manager 后台任务管理器
type Manager struct {
	mu    sync.RWMutex
	tasks map[string]*Task
	seq   atomic.Int64
}

// NewManager 创建后台任务管理器
func NewManager() *Manager {
	return &Manager{tasks: make(map[string]*Task)}
}

// Start 启动一个后台命令，返回任务 ID
func (m *Manager) Start(command, workDir, userID string) string {
	id := fmt.Sprintf("bg_%d", m.seq.Add(1))
	ctx, cancel := context.WithCancel(context.Background())

	t := &Task{
		ID:      id,
		Command: command,
		Status:  "running",
		WorkDir: workDir,
		Cancel:  cancel,
		Started: time.Now(),
		UserID:  userID,
	}

	m.mu.Lock()
	m.tasks[id] = t
	m.mu.Unlock()

	// 异步执行
	go func() {
		var cmd *exec.Cmd
		if runtime.GOOS == "windows" {
			cmd = exec.CommandContext(ctx, "cmd.exe", "/c", command)
		} else {
			cmd = exec.CommandContext(ctx, "bash", "-c", command)
		}
		if workDir != "" {
			cmd.Dir = workDir
		}
		cmd.Env = sanitizedEnvironment()

		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr

		err := cmd.Run()

		m.mu.Lock()
		defer m.mu.Unlock()
		if t, ok := m.tasks[id]; ok {
			t.Output = stdout.String()
			if stderr.Len() > 0 {
				t.Output += "\n[stderr] " + stderr.String()
			}
			if err != nil {
				t.Status = "failed"
				t.Output += fmt.Sprintf("\n[error] %v", err)
			} else {
				t.Status = "completed"
			}
		}
	}()

	return id
}

var allowedEnvironmentNames = map[string]struct{}{
	"COLORTERM": {}, "COMSPEC": {}, "HOME": {}, "HOMEDRIVE": {}, "HOMEPATH": {},
	"LANG": {}, "LANGUAGE": {}, "LC_ALL": {}, "LC_CTYPE": {}, "NO_COLOR": {},
	"OS": {}, "PATH": {}, "PATHEXT": {}, "SYSTEMROOT": {}, "TEMP": {}, "TERM": {},
	"TMP": {}, "TMPDIR": {}, "USERPROFILE": {}, "WINDIR": {},
}

func sanitizedEnvironment() []string {
	environment := make([]string, 0, len(allowedEnvironmentNames))
	for _, entry := range os.Environ() {
		name, _, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		if _, allowed := allowedEnvironmentNames[strings.ToUpper(name)]; allowed {
			environment = append(environment, entry)
		}
	}
	return environment
}

// Get 获取后台任务
func (m *Manager) Get(id string) (*Task, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t, ok := m.tasks[id]
	if !ok {
		return nil, false
	}
	// 返回副本，避免外部修改
	cp := *t
	return &cp, true
}

// Stop 停止后台任务
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return fmt.Errorf("任务 %s 不存在", id)
	}
	if t.Status != "running" {
		return fmt.Errorf("任务 %s 已结束", id)
	}
	t.Cancel()
	t.Status = "failed"
	t.Output += "\n[手动停止]"
	return nil
}

// List 列出所有后台任务
func (m *Manager) List(userID string) []*Task {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var result []*Task
	for _, t := range m.tasks {
		if userID == "" || t.UserID == userID {
			cp := *t
			result = append(result, &cp)
		}
	}
	return result
}
