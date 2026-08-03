package background

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// maxBackgroundOutputBytes caps the output captured per stream (stdout/stderr)
// so a runaway command cannot exhaust memory.
const maxBackgroundOutputBytes = 10 * 1024 * 1024 // 10MB limit

// limitedWriter wraps a bytes.Buffer and silently discards bytes beyond the
// configured cap. It reports the full write length to the caller so the command
// does not abort on a write error.
type limitedWriter struct {
	buf       bytes.Buffer
	remaining int64
	truncated bool
}

func newLimitedWriter(maxBytes int64) *limitedWriter {
	return &limitedWriter{remaining: maxBytes}
}

func (w *limitedWriter) Write(p []byte) (int, error) {
	if w.remaining <= 0 {
		w.truncated = true
		return len(p), nil // silently discard
	}
	toWrite := int64(len(p))
	if toWrite > w.remaining {
		toWrite = w.remaining
		w.truncated = true
	}
	n, err := w.buf.Write(p[:toWrite])
	w.remaining -= int64(n)
	return len(p), err
}

func (w *limitedWriter) String() string {
	s := w.buf.String()
	if w.truncated {
		s += "\n... [输出已截断，超出 10MB 限制]"
	}
	return s
}

// Task 后台任务
type Task struct {
	ID      string
	Command string
	Status  string // running / completed / failed
	Output  string
	WorkDir string
	Cancel  context.CancelFunc
	Started int64 // Unix 时间戳
	UserID  string
}

// Manager 后台任务管理器（SQLite 持久化）
type Manager struct {
	db     *sql.DB
	mu     sync.RWMutex
	cancel map[string]context.CancelFunc // 仅存活的取消句柄
}

// NewManager 创建后台任务管理器
func NewManager(db *sql.DB) *Manager {
	return &Manager{
		db:     db,
		cancel: make(map[string]context.CancelFunc),
	}
}

// RecoverOrphanedTasks 将上次运行中未完成的后台任务标记为失败
func (m *Manager) RecoverOrphanedTasks() {
	now := time.Now().Unix()
	_, _ = m.db.ExecContext(context.Background(), `
		UPDATE background_tasks
		SET status = 'failed', output = output || ? , updated_at = ?
		WHERE status = 'running'
	`, "\n[服务器重启]", now)
}

// Start 启动一个后台命令，返回任务 ID
func (m *Manager) Start(command, workDir, userID string) string {
	id := "bg_" + uuid.New().String()
	now := time.Now().Unix()

	ctx, cancel := context.WithCancel(context.Background())

	_, err := m.db.ExecContext(context.Background(), `
		INSERT INTO background_tasks (id, command, status, output, work_dir, user_id, started_at, updated_at)
		VALUES (?, ?, 'running', '', ?, ?, ?, ?)
	`, id, command, workDir, userID, now, now)
	if err != nil {
		cancel()
		return ""
	}

	m.mu.Lock()
	m.cancel[id] = cancel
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

		stdout := newLimitedWriter(maxBackgroundOutputBytes)
		stderr := newLimitedWriter(maxBackgroundOutputBytes)
		cmd.Stdout = stdout
		cmd.Stderr = stderr

		err := cmd.Run()

		var output string
		var status string
		output = stdout.String()
		if stderr.buf.Len() > 0 || stderr.truncated {
			output += "\n[stderr] " + stderr.String()
		}
		if err != nil {
			status = "failed"
			output += fmt.Sprintf("\n[error] %v", err)
		} else {
			status = "completed"
		}

		now := time.Now().Unix()
		_, _ = m.db.ExecContext(context.Background(), `
			UPDATE background_tasks SET status = ?, output = ?, updated_at = ?
			WHERE id = ?
		`, status, output, now, id)

		m.mu.Lock()
		delete(m.cancel, id)
		m.mu.Unlock()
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
	var t Task
	err := m.db.QueryRowContext(context.Background(), `
		SELECT id, command, status, output, work_dir, user_id, started_at
		FROM background_tasks WHERE id = ?
	`, id).Scan(&t.ID, &t.Command, &t.Status, &t.Output, &t.WorkDir, &t.UserID, &t.Started)
	if err == sql.ErrNoRows {
		return nil, false
	}
	if err != nil {
		return nil, false
	}
	// 运行中的任务附加 CancelFunc
	if t.Status == "running" {
		m.mu.RLock()
		t.Cancel = m.cancel[id]
		m.mu.RUnlock()
	}
	return &t, true
}

// Stop 停止后台任务
func (m *Manager) Stop(id string) error {
	m.mu.Lock()
	cancel, exists := m.cancel[id]
	if !exists {
		m.mu.Unlock()
		// 检查 DB 中是否存在
		var status string
		err := m.db.QueryRowContext(context.Background(),
			"SELECT status FROM background_tasks WHERE id = ?", id).Scan(&status)
		if err == sql.ErrNoRows {
			return fmt.Errorf("任务 %s 不存在", id)
		}
		return fmt.Errorf("任务 %s 已结束", id)
	}
	delete(m.cancel, id)
	m.mu.Unlock()

	cancel()

	now := time.Now().Unix()
	_, _ = m.db.ExecContext(context.Background(), `
		UPDATE background_tasks SET status = 'failed', output = output || ? , updated_at = ?
		WHERE id = ?
	`, "\n[手动停止]", now, id)

	return nil
}

// List 列出所有后台任务
func (m *Manager) List(userID string) []*Task {
	var rows *sql.Rows
	var err error
	if userID == "" {
		rows, err = m.db.QueryContext(context.Background(), `
			SELECT id, command, status, output, work_dir, user_id, started_at
			FROM background_tasks ORDER BY started_at DESC
		`)
	} else {
		rows, err = m.db.QueryContext(context.Background(), `
			SELECT id, command, status, output, work_dir, user_id, started_at
			FROM background_tasks WHERE user_id = ? ORDER BY started_at DESC
		`, userID)
	}
	if err != nil {
		return nil
	}
	defer rows.Close()

	var result []*Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.Command, &t.Status, &t.Output, &t.WorkDir, &t.UserID, &t.Started); err != nil {
			continue
		}
		result = append(result, &t)
	}
	return result
}
