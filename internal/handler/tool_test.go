package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"basic_agent/internal/agent"
	"basic_agent/internal/auth"

	"github.com/gin-gonic/gin"
)

type toolListResponse struct {
	Tools []struct {
		Name         string   `json:"name"`
		ReadOnly     bool     `json:"read_only"`
		SafeWrite    bool     `json:"safe_write"`
		Destructive  bool     `json:"destructive"`
		HITLRequired bool     `json:"hitl_required"`
		AllowedRoles []string `json:"allowed_roles"`
	} `json:"tools"`
}

func TestListToolsUsesRegistryRiskMetadataAndBackendACL(t *testing.T) {
	gin.SetMode(gin.TestMode)
	registry := agent.NewToolRegistry()
	if err := registry.RegisterAllTools(); err != nil {
		t.Fatalf("register tools: %v", err)
	}

	recorder := httptest.NewRecorder()
	ctx, _ := gin.CreateTestContext(recorder)
	NewToolHandler(registry).ListTools(ctx)
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body=%s", recorder.Code, recorder.Body.String())
	}

	var response toolListResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}

	byName := make(map[string]struct {
		readOnly     bool
		safeWrite    bool
		destructive  bool
		hitlRequired bool
		allowedRoles []string
	}, len(response.Tools))
	for _, item := range response.Tools {
		byName[item.Name] = struct {
			readOnly     bool
			safeWrite    bool
			destructive  bool
			hitlRequired bool
			allowedRoles []string
		}{item.ReadOnly, item.SafeWrite, item.Destructive, item.HITLRequired, item.AllowedRoles}
	}

	savePreference, ok := byName["save_preference"]
	if !ok {
		t.Fatal("save_preference is missing from tool API")
	}
	if savePreference.readOnly || !savePreference.safeWrite || savePreference.destructive {
		t.Fatalf("save_preference risk metadata = %#v", savePreference)
	}
	assertRolesMatchACL(t, "save_preference", savePreference.allowedRoles)

	deleteUser, ok := byName["delete_user"]
	if !ok {
		t.Fatal("delete_user is missing from tool API")
	}
	if deleteUser.readOnly || deleteUser.safeWrite || !deleteUser.destructive || !deleteUser.hitlRequired {
		t.Fatalf("delete_user risk metadata = %#v", deleteUser)
	}
	assertRolesMatchACL(t, "delete_user", deleteUser.allowedRoles)
}

func assertRolesMatchACL(t *testing.T, toolName string, got []string) {
	t.Helper()
	roles := []string{auth.RoleAdmin, auth.RoleVisitor}
	want := make([]string, 0, len(roles))
	for _, role := range roles {
		if auth.HasPermission(role, toolName) {
			want = append(want, role)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%s allowed roles = %v, want %v", toolName, got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("%s allowed roles = %v, want %v", toolName, got, want)
		}
	}
}
