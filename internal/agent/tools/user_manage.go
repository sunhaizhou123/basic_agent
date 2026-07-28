package tools

import (
	"context"
	"encoding/json"
	"fmt"

	"basic_agent/internal/auth"
)

// userStore 全局用户存储（由 main.go 通过 SetUserStore 注入）
var userStore auth.UserStore

// SetUserStore 设置用户存储（由 main.go 初始化时调用）
func SetUserStore(store auth.UserStore) {
	userStore = store
}

// ListUsersParams 查看所有用户参数（无参数，仅管理员可用）
type ListUsersParams struct{}

// ListUsersTool 查看所有注册用户（仅返回 ID、名字、角色，不暴露密码）
// RBAC 层确保只有 admin 可调用此工具
func ListUsersTool(ctx context.Context, _ ListUsersParams) (string, error) {
	if userStore == nil {
		return "", fmt.Errorf("用户存储未初始化")
	}

	users := userStore.List(ctx)
	if len(users) == 0 {
		return "暂无用户", nil
	}

	// 只返回公开信息，绝不暴露密码
	type userInfo struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Role string `json:"role"`
	}
	list := make([]userInfo, 0, len(users))
	for _, u := range users {
		list = append(list, userInfo{ID: u.ID, Name: u.Name, Role: u.Role})
	}

	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return "", fmt.Errorf("格式化用户列表失败: %w", err)
	}
	return string(data), nil
}
