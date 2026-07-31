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
	TenantID string `json:"tenant_id"`
	ID       string `json:"id"`
	Name     string `json:"name"`
	Password string `json:"-"`
	Role     string `json:"role"`
}

// rolePermissions 角色权限映射：角色 → 可调用工具列表。
//
// 两级角色设计：
//   - admin:   通配符 "*" — 全部工具可用。仅有一个预置账号 admin/admin123。
//   - visitor: 可使用显式列出的普通工具、owner-scoped 个人数据工具和内置技能；
//     不在 allowlist 中的新增能力默认拒绝。文件与 shell 另有路径及意图防护。
//
// 所有主动注册的账号默认为 visitor。admin 不可通过注册创建，只能通过创建用户 API 由已有 admin 操作。
var rolePermissions = map[string][]string{
	RoleAdmin: {"*"},
	RoleVisitor: {
		// 普通只读与工作区能力；写入和命令仍需经过 ApprovalMode、路径及意图防护。
		"get_weather", "calculator", "read", "glob", "grep",
		"code_search", "memory_search",
		"web_search", "web_fetch",
		"write", "batch_write", "edit", "notebook_edit", "bash",
		// 当前登录用户自己的偏好、记忆和历史。
		"save_preference", "list_preference", "save_memory", "recall_memory",
		"list_threads", "get_thread_history",
		// 用户交互、任务、定时任务和工作树。
		"ask_user_question", "enter_plan_mode", "exit_plan_mode",
		"task_create", "task_get", "task_list", "task_update", "task_output", "task_stop",
		"cron_create", "cron_delete", "cron_list",
		"enter_worktree", "exit_worktree",
		// Supervisor 编排工具：批量打包审批、依赖感知执行计划。
		// 内部每个操作仍走完整 Executor 管线（ACL → permission → approval → audit）。
		"batch_execute", "plan_execute",
			// 内置文档连接和专业子 Agent。
			"mcp_dingtalk", "mcp_wps",
		"explorer_agent*", "planner_agent*", "implementation_agent*",
		"reviewer_agent*", "research_agent*",
		// 当前内置 Skill 注册表。项目自定义 Skill 不自动放行；新增内置 Skill
		// 必须显式加入，并由回归测试校验此列表与 bundled registry 一致。
		"diagnose_skill", "memory_skill", "research_skill",
		"schedule_skill", "workspace_skill", "wps_skill",
	},
}

// roleDeniedPermissions 优先于 rolePermissions，作为系统数据管理入口的
// defense-in-depth 拒绝层。owner-scoped 的 list_threads/get_thread_history 不在此列。
var roleDeniedPermissions = map[string][]string{
	RoleVisitor: {
		"delete_user",
		"list_users",
		"delete_thread",
		"admin_recall_memory", "admin_save_memory", "delete_memory",
		"list_sessions", "delete_session",
	},
}

// HasPermission 检查角色是否有权限调用指定工具
// 拒绝规则优先；允许和拒绝规则均支持 "*" 与前缀通配符（如 "task_*"）。
func HasPermission(role, toolName string) bool {
	perms, ok := rolePermissions[role]
	if !ok {
		return false
	}
	if IsExplicitlyDenied(role, toolName) {
		return false
	}
	for _, p := range perms {
		if matchesPermission(p, toolName) {
			return true
		}
	}
	return false
}

// IsExplicitlyDenied reports whether a named deny rule applies. Callers that
// need to audit permission coverage can distinguish an intentional denial from
// the fail-closed default for an unclassified capability.
func IsExplicitlyDenied(role, toolName string) bool {
	for _, denied := range roleDeniedPermissions[role] {
		if matchesPermission(denied, toolName) {
			return true
		}
	}
	return false
}

func matchesPermission(pattern, toolName string) bool {
	return pattern == "*" ||
		pattern == toolName ||
		(strings.HasSuffix(pattern, "*") &&
			strings.HasPrefix(toolName, strings.TrimSuffix(pattern, "*")))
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
	s.users.Store("admin", &User{TenantID: "default", ID: "1", Name: "admin", Password: adminHash, Role: "admin"})
	s.users.Store("visitor", &User{TenantID: "default", ID: "2", Name: "visitor", Password: visitorHash, Role: "visitor"})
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
	if user.TenantID == "" {
		user.TenantID = "default"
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
