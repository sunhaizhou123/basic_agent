package auth

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"golang.org/x/crypto/bcrypt"
)

const (
	RoleAdmin   = "admin"
	RoleVisitor = "visitor"
)

// IsValidRole reports whether role is one of the explicitly supported roles.
// Role assignment is a security boundary, so unknown values are rejected
// instead of being stored and only failing later during authorization.
func IsValidRole(role string) bool {
	switch role {
	case RoleAdmin, RoleVisitor:
		return true
	default:
		return false
	}
}

func validateRole(role string) error {
	if !IsValidRole(role) {
		return fmt.Errorf("invalid role %q", role)
	}
	return nil
}

// User 用户模型
type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Password string `json:"-"`
	Role     string `json:"role"`
}

// rolePermissions 角色权限映射：角色 → 可调用工具列表。
//
// 两级角色设计：
//   - admin:   通配符 "*" — 全部工具可用。仅有一个预置账号 admin/admin123。
//   - visitor: 只读工具 + 个人偏好记忆。不可修改系统数据（文件/命令/任务/cron/worktree）。
//
// 所有主动注册的账号默认为 visitor。admin 不可通过注册创建，只能通过创建用户 API 由已有 admin 操作。
var rolePermissions = map[string][]string{
	"admin": {"*"},
	"visitor": {
		// --- 只读信息工具 ---
		"get_weather", "calculator", "grep", "glob", "read",
		"web_search", "web_fetch",
		// --- 个人数据（偏好与记忆，不涉及系统数据） ---
		"save_preference", "list_preference",
		"save_memory", "recall_memory",
		// --- 用户交互 ---
		"ask_user_question",
		"enter_plan_mode", "exit_plan_mode",
		// --- 只读子 Agent（不含 workspace_agent，因其需要文件/命令权限） ---
		"math_agent", "research_agent",
		// --- 只读任务/定时查询 ---
		"task_get", "task_list", "task_output", "cron_list",
		// --- 只读 MCP 文档 ---
		"mcp_dingtalk", "mcp_wps",
	},
}

// HasPermission 检查角色是否有权限调用指定工具
// 支持通配符 "*" 和前缀通配符（如 "task_*"）
func HasPermission(role, toolName string) bool {
	perms, ok := rolePermissions[role]
	if !ok {
		return false
	}
	for _, p := range perms {
		if p == "*" || p == toolName {
			return true
		}
		// 前缀通配符：如 "task_*" 匹配 "task_create"、"task_list" 等
		if strings.HasSuffix(p, "*") && strings.HasPrefix(toolName, strings.TrimSuffix(p, "*")) {
			return true
		}
	}
	return false
}

// HashPassword 对密码进行 bcrypt 哈希
func HashPassword(password string) (string, error) {
	bytes, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(bytes), nil
}

// CheckPassword 验证密码是否匹配哈希
func CheckPassword(password, hash string) bool {
	err := bcrypt.CompareHashAndPassword([]byte(hash), []byte(password))
	return err == nil
}

// UserStore 用户存储抽象接口
type UserStore interface {
	GetByName(ctx context.Context, name string) (*User, error)
	List(ctx context.Context) []*User
	Create(ctx context.Context, user *User) error
	UpdateRole(ctx context.Context, userID string, role string) error
}

// InMemoryUserStore 内存版用户存储
type InMemoryUserStore struct {
	mu    sync.Mutex
	users sync.Map
}

// NewInMemoryUserStore 创建内存版用户存储，含预置 admin 账号（密码已哈希）
// 仅预置一个 admin（admin/admin123）和一个演示 visitor（visitor/visitor123）
func NewInMemoryUserStore() *InMemoryUserStore {
	s := &InMemoryUserStore{}
	adminHash, _ := HashPassword("admin123")
	visitorHash, _ := HashPassword("visitor123")
	s.users.Store("admin", &User{ID: "1", Name: "admin", Password: adminHash, Role: "admin"})
	s.users.Store("visitor", &User{ID: "2", Name: "visitor", Password: visitorHash, Role: "visitor"})
	return s
}

func (s *InMemoryUserStore) GetByName(_ context.Context, name string) (*User, error) {
	v, ok := s.users.Load(name)
	if !ok {
		return nil, &AuthError{Message: "用户不存在"}
	}
	user := *v.(*User)
	return &user, nil
}

func (s *InMemoryUserStore) List(_ context.Context) []*User {
	var result []*User
	s.users.Range(func(_, v any) bool {
		user := *v.(*User)
		result = append(result, &user)
		return true
	})
	return result
}

func (s *InMemoryUserStore) Create(_ context.Context, user *User) error {
	if user == nil {
		return &AuthError{Message: "user is required"}
	}
	if err := validateRole(user.Role); err != nil {
		return err
	}
	if strings.TrimSpace(user.ID) == "" || strings.TrimSpace(user.Name) == "" || user.Password == "" {
		return &AuthError{Message: "user id, name and password are required"}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	copy := *user
	if _, loaded := s.users.LoadOrStore(user.Name, &copy); loaded {
		return &AuthError{Message: "用户已存在"}
	}
	return nil
}

func (s *InMemoryUserStore) UpdateRole(_ context.Context, userID string, role string) error {
	if err := validateRole(role); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var found bool
	s.users.Range(func(key, v any) bool {
		u := v.(*User)
		if u.ID == userID {
			copy := *u
			copy.Role = role
			s.users.Store(key, &copy)
			found = true
			return false
		}
		return true
	})
	if !found {
		return &AuthError{Message: "用户不存在"}
	}
	return nil
}
