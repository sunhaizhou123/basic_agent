package handler

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"basic_agent/internal/auth"

	"github.com/gin-gonic/gin"
)

// setupTestRouter 创建测试用 Gin 引擎和路由
func setupTestRouter() (*gin.Engine, *auth.InMemoryUserStore, *auth.InMemorySessionStore) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	userStore := auth.NewInMemoryUserStore()
	sessionStore := auth.NewInMemorySessionStore(3600)
	authHandler := NewAuthHandler(sessionStore, userStore)

	api := r.Group("/api/v1")
	api.POST("/auth/login", authHandler.Login)
	api.POST("/auth/register", authHandler.Register)

	authorized := api.Group("")
	authorized.Use(auth.AuthMiddleware(sessionStore, userStore))
	{
		authorized.POST("/auth/logout", authHandler.Logout)
		authorized.GET("/auth/me", authHandler.Me)
		authorized.GET("/users", authHandler.ListUsers)
	}

	return r, userStore, sessionStore
}

// loginHelper 辅助函数：登录并返回 session cookie
func loginHelper(t *testing.T, r *gin.Engine, username, password string) (*http.Cookie, string) {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"username": username, "password": password})
	req := httptest.NewRequest("POST", "/api/v1/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("登录失败: status=%d, body=%s", w.Code, w.Body.String())
	}

	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)

	sessionID := ""
	if sid, ok := resp["session_id"].(string); ok {
		sessionID = sid
	}

	var cookie *http.Cookie
	for _, c := range w.Result().Cookies() {
		if c.Name == "session_id" {
			cookie = c
			break
		}
	}

	return cookie, sessionID
}

// --- 登录测试 ---
func TestLogin_Success(t *testing.T) {
	r, _, _ := setupTestRouter()

	body, _ := json.Marshal(map[string]string{"username": "admin", "password": "admin123"})
	req := httptest.NewRequest("POST", "/api/v1/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("admin 登录应成功: status=%d, body=%s", w.Code, w.Body.String())
	}

	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)
	if resp["session_id"] == "" {
		t.Error("登录成功应返回 session_id")
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "session_id" {
		t.Fatalf("login did not set session cookie: %#v", cookies)
	}
	if !cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie must be HttpOnly and SameSite=Lax: %#v", cookies[0])
	}
}

func TestLogin_WrongPassword(t *testing.T) {
	r, _, _ := setupTestRouter()

	body, _ := json.Marshal(map[string]string{"username": "admin", "password": "wrong"})
	req := httptest.NewRequest("POST", "/api/v1/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("错误密码应返回 401: status=%d", w.Code)
	}
}

func TestLogin_NonexistentUser(t *testing.T) {
	r, _, _ := setupTestRouter()

	body, _ := json.Marshal(map[string]string{"username": "hacker", "password": "pass"})
	req := httptest.NewRequest("POST", "/api/v1/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("不存在的用户应返回 401: status=%d", w.Code)
	}
}

// --- 注册测试 ---
func TestRegister_Success(t *testing.T) {
	r, _, _ := setupTestRouter()

	body, _ := json.Marshal(map[string]string{"username": "newuser", "password": "pass123"})
	req := httptest.NewRequest("POST", "/api/v1/auth/register", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusCreated {
		t.Errorf("注册应成功: status=%d, body=%s", w.Code, w.Body.String())
	}

	var resp map[string]any
	json.Unmarshal(w.Body.Bytes(), &resp)
	user, _ := resp["user"].(map[string]any)
	if user["role"] != "visitor" {
		t.Error("新注册用户默认应为 visitor 角色")
	}
}

func TestRegister_AdminBlocked(t *testing.T) {
	r, _, _ := setupTestRouter()

	body, _ := json.Marshal(map[string]string{"username": "admin", "password": "pass123"})
	req := httptest.NewRequest("POST", "/api/v1/auth/register", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Errorf("admin 注册应返回 403: status=%d", w.Code)
	}
}

func TestRegister_DuplicateUsername(t *testing.T) {
	r, _, _ := setupTestRouter()

	// 先注册一次
	body, _ := json.Marshal(map[string]string{"username": "duptest", "password": "pass123"})
	req := httptest.NewRequest("POST", "/api/v1/auth/register", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusCreated {
		t.Fatalf("首次注册应返回 201: status=%d", w.Code)
	}

	// 再次注册相同用户名
	w = httptest.NewRecorder()
	body, _ = json.Marshal(map[string]string{"username": "duptest", "password": "pass456"})
	req = httptest.NewRequest("POST", "/api/v1/auth/register", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)

	if w.Code != http.StatusConflict {
		t.Errorf("重复用户名应返回 409: status=%d", w.Code)
	}
}

func TestRegister_RejectsWeakPassword(t *testing.T) {
	r, _, _ := setupTestRouter()
	body, _ := json.Marshal(map[string]string{"username": "newuser", "password": "short"})
	req := httptest.NewRequest("POST", "/api/v1/auth/register", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("weak password status=%d, want 400", w.Code)
	}
}

// --- 认证中间件测试 ---
func TestAuthMiddleware_NoSessionID(t *testing.T) {
	r, _, _ := setupTestRouter()

	req := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("无 sessionId 应返回 401: status=%d", w.Code)
	}
}

func TestAuthMiddleware_InvalidSessionID(t *testing.T) {
	r, _, _ := setupTestRouter()

	req := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer invalid_session_id")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusUnauthorized {
		t.Errorf("非法 sessionId 应返回 401: status=%d", w.Code)
	}
}

func TestAuthMiddleware_BlankBearerFallsBackToCookie(t *testing.T) {
	r, _, _ := setupTestRouter()
	cookie, _ := loginHelper(t, r, "admin", "admin123")
	if cookie == nil {
		t.Fatal("login did not return a cookie")
	}
	req := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer ")
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("blank bearer should fall back to cookie: status=%d body=%s", w.Code, w.Body.String())
	}
}

func TestAuthMiddleware_ValidSession(t *testing.T) {
	r, _, _ := setupTestRouter()

	_, sessionID := loginHelper(t, r, "admin", "admin123")

	req := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+sessionID)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Errorf("有效 session 应返回 200: status=%d, body=%s", w.Code, w.Body.String())
	}
}

// --- 用户列表不返回密码测试 ---
func TestListUsers_NoPasswordLeak(t *testing.T) {
	r, _, _ := setupTestRouter()

	_, sessionID := loginHelper(t, r, "admin", "admin123")

	req := httptest.NewRequest("GET", "/api/v1/users", nil)
	req.Header.Set("Authorization", "Bearer "+sessionID)
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("ListUsers 应成功: status=%d", w.Code)
	}

	var users []map[string]any
	json.Unmarshal(w.Body.Bytes(), &users)

	for _, u := range users {
		if _, hasPassword := u["password"]; hasPassword {
			t.Error("ListUsers 不应该返回 password 字段")
		}
		if _, hasID := u["id"]; !hasID {
			t.Error("用户应该有 id 字段")
		}
		if _, hasName := u["name"]; !hasName {
			t.Error("用户应该有 name 字段")
		}
		if _, hasRole := u["role"]; !hasRole {
			t.Error("用户应该有 role 字段")
		}
	}
}

// --- 多用户隔离测试 ---
func TestMultiUserIsolation_LoginDifferentSessions(t *testing.T) {
	r, _, _ := setupTestRouter()

	_, adminSession := loginHelper(t, r, "admin", "admin123")
	_, visitorSession := loginHelper(t, r, "visitor", "visitor123")

	if adminSession == visitorSession {
		t.Error("不同用户的 sessionId 应该不同")
	}

	// 各自的 session 应该正确标识身份
	req1 := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
	req1.Header.Set("Authorization", "Bearer "+adminSession)
	w1 := httptest.NewRecorder()
	r.ServeHTTP(w1, req1)

	var me1 map[string]any
	json.Unmarshal(w1.Body.Bytes(), &me1)
	if me1["role"] != "admin" {
		t.Errorf("admin session 应该识别为 admin 角色: got %v", me1["role"])
	}

	req2 := httptest.NewRequest("GET", "/api/v1/auth/me", nil)
	req2.Header.Set("Authorization", "Bearer "+visitorSession)
	w2 := httptest.NewRecorder()
	r.ServeHTTP(w2, req2)

	var me2 map[string]any
	json.Unmarshal(w2.Body.Bytes(), &me2)
	if me2["role"] != "visitor" {
		t.Errorf("visitor session 应该识别为 visitor 角色: got %v", me2["role"])
	}
}

// --- mapsEqual 测试 ---
func TestMapsEqual(t *testing.T) {
	tests := []struct {
		name string
		a    map[string]string
		b    map[string]string
		want bool
	}{
		{"相同", map[string]string{"a": "1"}, map[string]string{"a": "1"}, true},
		{"不同值", map[string]string{"a": "1"}, map[string]string{"a": "2"}, false},
		{"不同键", map[string]string{"a": "1"}, map[string]string{"b": "1"}, false},
		{"不同长度", map[string]string{"a": "1"}, map[string]string{"a": "1", "b": "2"}, false},
		{"都为空", map[string]string{}, map[string]string{}, true},
		{"nil vs 空", nil, map[string]string{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := mapsEqual(tt.a, tt.b); got != tt.want {
				t.Errorf("mapsEqual() = %v, want %v", got, tt.want)
			}
		})
	}
}
