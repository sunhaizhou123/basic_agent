package auth

import (
	"context"
	"sync"
)

// User 用户模型
type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Password string `json:"-"`
	Role     string `json:"role"`
}

// RolePermissions 角色权限映射：角色 → 可调用工具列表
var RolePermissions = map[string][]string{
	"admin":   {"*"},
	"visitor": {"get_weather", "calculator", "grep_file"},
}

// HasPermission 检查角色是否有权限调用指定工具
func HasPermission(role, toolName string) bool {
	perms, ok := RolePermissions[role]
	if !ok {
		return false
	}
	for _, p := range perms {
		if p == "*" || p == toolName {
			return true
		}
	}
	return false
}

// UserStore 用户存储接口
type UserStore interface {
	GetByName(ctx context.Context, name string) (*User, error)
	List(ctx context.Context) []*User
	Create(ctx context.Context, user *User) error
	UpdateRole(ctx context.Context, userID string, role string) error
}

// InMemoryUserStore 内存版用户存储
type InMemoryUserStore struct {
	users sync.Map
}

// NewInMemoryUserStore 创建内存版用户存储，含预置演示用户
func NewInMemoryUserStore() *InMemoryUserStore {
	s := &InMemoryUserStore{}
	// 预置演示用户
	s.users.Store("admin", &User{ID: "1", Name: "admin", Password: "admin123", Role: "admin"})
	s.users.Store("visitor", &User{ID: "2", Name: "visitor", Password: "visitor123", Role: "visitor"})
	return s
}

func (s *InMemoryUserStore) GetByName(_ context.Context, name string) (*User, error) {
	v, ok := s.users.Load(name)
	if !ok {
		return nil, &AuthError{Message: "用户不存在"}
	}
	return v.(*User), nil
}

func (s *InMemoryUserStore) List(_ context.Context) []*User {
	var result []*User
	s.users.Range(func(_, v any) bool {
		result = append(result, v.(*User))
		return true
	})
	return result
}

func (s *InMemoryUserStore) Create(_ context.Context, user *User) error {
	s.users.Store(user.Name, user)
	return nil
}

func (s *InMemoryUserStore) UpdateRole(_ context.Context, userID string, role string) error {
	var found *User
	s.users.Range(func(_, v any) bool {
		u := v.(*User)
		if u.ID == userID {
			u.Role = role
			found = u
			return false
		}
		return true
	})
	if found == nil {
		return &AuthError{Message: "用户不存在"}
	}
	return nil
}
