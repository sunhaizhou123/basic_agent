package auth

import (
	"context"
	"errors"
	"testing"
)

// --- ACL Allow: admin 调用 delete_user 成功 ---
func TestACLAllow_AdminDeleteUser(t *testing.T) {
	err := ACLInterceptor(
		WithAuthContext(context.Background(), &AuthContext{UserID: "1", Role: "admin"}),
		"delete_user",
	)
	if err != nil {
		t.Fatalf("admin 调用 delete_user 应该被允许，实际被拒绝: %v", err)
	}
}

// --- ACL Deny: visitor 调用 delete_user 被拒 ---
func TestACLDeny_VisitorDeleteUser(t *testing.T) {
	err := ACLInterceptor(
		WithAuthContext(context.Background(), &AuthContext{UserID: "2", Role: "visitor"}),
		"delete_user",
	)
	if err == nil {
		t.Fatal("visitor 调用 delete_user 应该被拒绝")
	}
}

// --- ACL Deny: 未知角色被拒（fail-closed）---
func TestACLDeny_UnknownRole(t *testing.T) {
	err := ACLInterceptor(
		WithAuthContext(context.Background(), &AuthContext{UserID: "99", Role: "hacker"}),
		"get_weather",
	)
	if err == nil {
		t.Fatal("未知角色应该被拒绝（fail-closed）")
	}
}

// --- ACL Deny: 无 AuthContext 被拒 ---
func TestACLDeny_NoAuthContext(t *testing.T) {
	err := ACLInterceptor(context.Background(), "get_weather")
	if err == nil {
		t.Fatal("无 AuthContext 应该被拒绝")
	}
}

// --- ACL Allow: visitor 调用只读工具 ---
func TestACLAllow_VisitorReadOnly(t *testing.T) {
	tools := []string{"get_weather", "calculator", "read", "glob", "grep", "web_search", "web_fetch"}
	for _, tool := range tools {
		err := ACLInterceptor(
			WithAuthContext(context.Background(), &AuthContext{UserID: "2", Role: "visitor"}),
			tool,
		)
		if err != nil {
			t.Errorf("visitor 调用 %s 应该被允许", tool)
		}
	}
}

// --- ACL Allow: visitor 调用记忆工具 ---
func TestACLAllow_VisitorMemoryTools(t *testing.T) {
	tools := []string{"save_preference", "list_preference", "save_memory", "recall_memory"}
	for _, tool := range tools {
		err := ACLInterceptor(
			WithAuthContext(context.Background(), &AuthContext{UserID: "2", Role: "visitor"}),
			tool,
		)
		if err != nil {
			t.Errorf("visitor 调用 %s 应该被允许", tool)
		}
	}
}

// --- ACL Deny: visitor 调用危险工具被拒 ---
func TestACLDeny_VisitorDestructive(t *testing.T) {
	tools := []string{"write", "edit", "bash", "delete_user", "notebook_edit",
		"task_create", "task_update", "cron_create", "cron_delete",
		"enter_worktree", "exit_worktree", "workspace_agent"}
	for _, tool := range tools {
		err := ACLInterceptor(
			WithAuthContext(context.Background(), &AuthContext{UserID: "2", Role: "visitor"}),
			tool,
		)
		if err == nil {
			t.Errorf("visitor 调用 %s 应该被拒绝", tool)
		}
	}
}

// --- HasPermission 测试 ---
func TestHasPermission_AdminWildcard(t *testing.T) {
	if !HasPermission("admin", "any_tool") {
		t.Error("admin 应该有通配符权限")
	}
}

func TestHasPermission_VisitorAllowed(t *testing.T) {
	if !HasPermission("visitor", "get_weather") {
		t.Error("visitor 应该有 get_weather 权限")
	}
}

func TestHasPermission_VisitorDenied(t *testing.T) {
	if HasPermission("visitor", "delete_user") {
		t.Error("visitor 不应该有 delete_user 权限")
	}
}

func TestHasPermission_UnknownRole(t *testing.T) {
	if HasPermission("nonexistent", "get_weather") {
		t.Error("未知角色不应该有权限（fail-closed）")
	}
}

func TestHasPermission_VisitorTools(t *testing.T) {
	if !HasPermission("visitor", "get_weather") {
		t.Error("visitor 应该有 get_weather 权限")
	}
	if HasPermission("visitor", "write") {
		t.Error("visitor 不应该有 write 权限")
	}
	if HasPermission("visitor", "bash") {
		t.Error("visitor 不应该有 bash 权限")
	}
	if HasPermission("visitor", "delete_user") {
		t.Error("visitor 不应该有 delete_user 权限")
	}
}

func TestIsValidRole(t *testing.T) {
	for _, role := range []string{RoleAdmin, RoleVisitor} {
		if !IsValidRole(role) {
			t.Fatalf("expected supported role %q to be valid", role)
		}
	}
	for _, role := range []string{"", "owner", "ADMIN", "hacker"} {
		if IsValidRole(role) {
			t.Fatalf("expected unknown role %q to be invalid", role)
		}
	}
}

// --- Session 校验 ---
func TestSessionValidation_ValidSession(t *testing.T) {
	store := NewInMemorySessionStore(3600)
	sess, err := store.Create(context.Background(), "user1")
	if err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}
	got, err := store.Get(context.Background(), sess.ID)
	if err != nil {
		t.Fatalf("获取会话失败: %v", err)
	}
	if got.UserID != "user1" {
		t.Errorf("UserID 不匹配: got %s, want user1", got.UserID)
	}
}

func TestSessionValidation_InvalidSessionID(t *testing.T) {
	store := NewInMemorySessionStore(3600)
	_, err := store.Get(context.Background(), "nonexistent")
	if err == nil {
		t.Error("非法 sessionId 应该返回错误")
	}
}

func TestSessionCreationRejectsMissingOwner(t *testing.T) {
	store := NewInMemorySessionStore(3600)
	if _, err := store.Create(context.Background(), ""); !errors.Is(err, ErrSessionInvalid) {
		t.Fatalf("missing owner error = %v, want %v", err, ErrSessionInvalid)
	}
}

func TestInMemorySessionGetReturnsCopy(t *testing.T) {
	store := NewInMemorySessionStore(3600)
	session, err := store.Create(context.Background(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	loaded, err := store.Get(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	loaded.UserID = "attacker"
	reloaded, err := store.Get(context.Background(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.UserID != "owner" {
		t.Fatalf("session store leaked a mutable pointer: %#v", reloaded)
	}
}

// --- Session 过期 ---
func TestSessionExpiry(t *testing.T) {
	store := NewInMemorySessionStore(1) // 1秒 TTL
	sess, err := store.Create(context.Background(), "user1")
	if err != nil {
		t.Fatalf("创建会话失败: %v", err)
	}
	// 等待过期
	// 注意：这个测试依赖时间，使用短 TTL
	// 手动修改 ExpiresAt 来模拟
	sess.ExpiresAt = 0 // 已过期
	store.sessions.Store(sess.ID, sess)

	_, err = store.Get(context.Background(), sess.ID)
	if err == nil {
		t.Error("过期 sessionId 应该返回错误")
	}
}

// --- 多用户隔离 ---
func TestMultiUserIsolation(t *testing.T) {
	store := NewInMemorySessionStore(3600)
	sess1, _ := store.Create(context.Background(), "user1")
	sess2, _ := store.Create(context.Background(), "user2")

	got1, _ := store.Get(context.Background(), sess1.ID)
	got2, _ := store.Get(context.Background(), sess2.ID)

	if got1.UserID == got2.UserID {
		t.Error("不同用户的 session 应该有不同的 UserID")
	}
	if got1.ID == got2.ID {
		t.Error("不同用户的 session 应该有不同的 SessionID")
	}
}

// --- Password hashing ---
func TestPasswordHashing(t *testing.T) {
	hash, err := HashPassword("test123")
	if err != nil {
		t.Fatalf("HashPassword 失败: %v", err)
	}
	if !CheckPassword("test123", hash) {
		t.Error("密码验证应该成功")
	}
	if CheckPassword("wrong", hash) {
		t.Error("错误密码验证不应该成功")
	}
}

func TestPasswordHashing_DifferentHashes(t *testing.T) {
	hash1, _ := HashPassword("same")
	hash2, _ := HashPassword("same")
	if hash1 == hash2 {
		t.Error("相同密码的两次哈希应该不同（bcrypt salt）")
	}
}

// --- AuthContext 传播 ---
func TestAuthContextPropagation(t *testing.T) {
	ac := &AuthContext{UserID: "1", UserName: "admin", Role: "admin", SessionID: "abc"}
	ctx := WithAuthContext(context.Background(), ac)
	got := GetAuthContext(ctx)
	if got == nil {
		t.Fatal("AuthContext 应该从 context 中取出")
	}
	if got.UserID != "1" {
		t.Errorf("UserID 不匹配: got %s, want 1", got.UserID)
	}
}

func TestAuthContext_NilWhenMissing(t *testing.T) {
	got := GetAuthContext(context.Background())
	if got != nil {
		t.Error("没有注入 AuthContext 时应该返回 nil")
	}
}

// --- InMemoryUserStore ---
func TestInMemoryUserStore_GetByName(t *testing.T) {
	store := NewInMemoryUserStore()
	user, err := store.GetByName(context.Background(), "admin")
	if err != nil {
		t.Fatalf("获取 admin 用户失败: %v", err)
	}
	if user.Role != "admin" {
		t.Errorf("admin 角色不匹配: got %s", user.Role)
	}
}

func TestInMemoryUserStore_GetByName_NotFound(t *testing.T) {
	store := NewInMemoryUserStore()
	_, err := store.GetByName(context.Background(), "nonexistent")
	if err == nil {
		t.Error("不存在的用户应该返回错误")
	}
}

func TestInMemoryUserStore_Create(t *testing.T) {
	store := NewInMemoryUserStore()
	hash, _ := HashPassword("password123")
	user := &User{ID: "10", Name: "testuser", Password: hash, Role: "visitor"}
	err := store.Create(context.Background(), user)
	if err != nil {
		t.Fatalf("创建用户失败: %v", err)
	}
	got, err := store.GetByName(context.Background(), "testuser")
	if err != nil {
		t.Fatalf("获取刚创建的用户失败: %v", err)
	}
	if got.ID != "10" {
		t.Errorf("ID 不匹配: got %s, want 10", got.ID)
	}
}

func TestInMemoryUserStore_UpdateRole(t *testing.T) {
	store := NewInMemoryUserStore()
	err := store.UpdateRole(context.Background(), "2", "admin")
	if err != nil {
		t.Fatalf("更新角色失败: %v", err)
	}
	user, _ := store.GetByName(context.Background(), "visitor")
	if user.Role != "admin" {
		t.Errorf("角色未更新: got %s, want admin", user.Role)
	}
}

func TestInMemoryUserStore_RejectsUnknownRole(t *testing.T) {
	store := NewInMemoryUserStore()
	if err := store.UpdateRole(context.Background(), "2", "owner"); err == nil {
		t.Fatal("unknown role must be rejected")
	}
	user, err := store.GetByName(context.Background(), "visitor")
	if err != nil {
		t.Fatalf("load visitor: %v", err)
	}
	if user.Role != RoleVisitor {
		t.Fatalf("rejected update changed role: got %q", user.Role)
	}

	if err := store.Create(context.Background(), &User{
		ID: "10", Name: "invalid-role-user", Password: "hash", Role: "owner",
	}); err == nil {
		t.Fatal("creating a user with an unknown role must be rejected")
	}
}

func TestInMemoryUserStore_PasswordsAreHashed(t *testing.T) {
	store := NewInMemoryUserStore()
	admin, _ := store.GetByName(context.Background(), "admin")
	if admin.Password == "admin123" {
		t.Error("预置用户密码不应为明文")
	}
	if !CheckPassword("admin123", admin.Password) {
		t.Error("预置用户密码哈希验证失败")
	}
}
