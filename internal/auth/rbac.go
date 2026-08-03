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

// ToolMetaBrief is the subset of agent.ToolMeta needed for ACL decisions.
// Defined here to avoid importing agent (preserving dependency direction).
type ToolMetaBrief struct {
	ReadOnly      bool
	SafeWrite     bool
	Destructive   bool
	HITLRequired  bool
	HITLAdminSkip bool
	Delegation    bool
}

// ToolMetaProvider supplies tool metadata for ACL decisions.
// When available, ACLInterceptor derives role access from ToolMeta flags
// instead of the static rolePermissions map.
type ToolMetaProvider interface {
	GetToolMetaBrief(toolName string) (ToolMetaBrief, bool)
}

// HasPermissionForMeta derives role access from ToolMeta flags.
// This replaces the static rolePermissions map for tools that have
// registered metadata.
func HasPermissionForMeta(role string, meta ToolMetaBrief) bool {
	if role == RoleAdmin {
		return true
	}
	if role != RoleVisitor {
		return false
	}
	// Visitor rules derived from ToolMeta:
	if meta.ReadOnly {
		return true
	}
	if meta.SafeWrite {
		return true
	}
	if meta.Delegation {
		return true
	}
	if meta.Destructive && meta.HITLRequired {
		return false // admin-only
	}
	if meta.Destructive && meta.HITLAdminSkip {
		return true // allowed with HITL
	}
	if meta.HITLAdminSkip {
		return true // allowed with HITL
	}
	return false
}

// rolePermissions 角色权限映射：角色 → 可调用工具列表。
//
// 现代权限架构分为两层：
//
//  1. ToolMeta 驱动层（优先）：具有 ToolMeta 的工具（read/write/bash/glob 等）由
//     ACLInterceptor 从 ToolMeta 标志位推导权限，不依赖此映射表。当
//     ToolMetaProvider 可用时，ACLInterceptor 优先使用 ToolMeta 推导。
//
//  2. 静态映射层（兜底）：仅保留动态注册的、无 ToolMeta 的工具。
//     - Supervisor 编排工具（batch_execute, plan_execute）在运行时动态注册
//     - 子 Agent（explorer_agent* 等）注册为 delegation 工具，Delegation=true
//
// 注意：Skill（diagnose/memory/research/schedule/workspace）不再作为独立子 Agent
// 注册。Skill 是上下文注入机制，其 SystemPrompt 由 Supervisor 传给已有子 Agent，
// 不生成新的 delegation 工具，因此无需在此映射表中出现。旧版的 xxx_skill 条目
// 已移除。Skill 中声明的 allowed-tools 仅作为指令约束，由 Supervisor prompt
// 和子 Agent 的 LLM 遵循能力保障，不参与 RBAC 权限决策。
var rolePermissions = map[string][]string{
	RoleAdmin: {"*"},
	RoleVisitor: {
		// Supervisor 编排工具（由 Supervisor 运行时动态注册，无 ToolMeta）
		"batch_execute", "plan_execute",
		// 专业子 Agent（动态注册为 delegation 工具，ToolMeta.Delegation=true）
		"explorer_agent*", "planner_agent*", "implementation_agent*",
		"reviewer_agent*", "research_agent*",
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
	GetByID(ctx context.Context, id string) (*User, error)
	List(ctx context.Context) []*User
	Create(ctx context.Context, user *User) error
	UpdateRole(ctx context.Context, userID string, role string) error
}

// InMemoryUserStore 内存版用户存储
type InMemoryUserStore struct {
	mu    sync.RWMutex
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
	s.mu.RLock()
	defer s.mu.RUnlock()
	v, ok := s.users.Load(name)
	if !ok {
		return nil, &AuthError{Message: "用户不存在"}
	}
	user := *v.(*User)
	return &user, nil
}

func (s *InMemoryUserStore) GetByID(_ context.Context, id string) (*User, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var found *User
	s.users.Range(func(_, v any) bool {
		u := v.(*User)
		if u.ID == id {
			cloned := *u
			found = &cloned
			return false
		}
		return true
	})
	if found == nil {
		return nil, &AuthError{Message: "用户不存在"}
	}
	return found, nil
}

func (s *InMemoryUserStore) List(_ context.Context) []*User {
	s.mu.RLock()
	defer s.mu.RUnlock()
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
	cloned := *user
	if _, loaded := s.users.LoadOrStore(user.Name, &cloned); loaded {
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
			cloned := *u
			cloned.Role = role
			s.users.Store(key, &cloned)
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
