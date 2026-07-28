package tools

import (
	"context"
	"testing"

	"basic_agent/internal/auth"
	"basic_agent/internal/memory"
)

// --- SaveMemoryTool 测试 ---

func TestSaveMemoryTool_SavesFact(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	result, err := SaveMemoryTool(ctx, SaveMemoryParams{
		Category: "fact",
		Key:      "project",
		Value:    "在做Go项目",
	})
	if err != nil {
		t.Fatalf("保存事实失败: %v", err)
	}
	if result == "" {
		t.Error("应该返回确认信息")
	}

	// 验证存储
	got, _ := store.Get(ctx, "u1", "fact:project")
	if got != "在做Go项目" {
		t.Errorf("存储值不匹配: got %q, want %q", got, "在做Go项目")
	}
}

func TestSaveMemoryTool_SavesHabit(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	_, err := SaveMemoryTool(ctx, SaveMemoryParams{
		Category: "habit",
		Key:      "work_hours",
		Value:    "通常9点上班",
	})
	if err != nil {
		t.Fatalf("保存习惯失败: %v", err)
	}

	got, _ := store.Get(ctx, "u1", "habit:work_hours")
	if got != "通常9点上班" {
		t.Errorf("存储值不匹配: got %q", got)
	}
}

func TestSaveMemoryTool_SavesHistory(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	_, err := SaveMemoryTool(ctx, SaveMemoryParams{
		Category: "history",
		Key:      "visited_paris",
		Value:    "2024年去过巴黎",
	})
	if err != nil {
		t.Fatalf("保存历史失败: %v", err)
	}

	got, _ := store.Get(ctx, "u1", "history:visited_paris")
	if got != "2024年去过巴黎" {
		t.Errorf("存储值不匹配: got %q", got)
	}
}

func TestSaveMemoryTool_InvalidCategory(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	_, err := SaveMemoryTool(ctx, SaveMemoryParams{
		Category: "invalid",
		Key:      "test",
		Value:    "test",
	})
	if err == nil {
		t.Error("无效类别应该返回错误")
	}
}

func TestSaveMemoryTool_EmptyFields(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	_, err := SaveMemoryTool(ctx, SaveMemoryParams{Category: "", Key: "test", Value: "test"})
	if err == nil {
		t.Error("空类别应该返回错误")
	}

	_, err = SaveMemoryTool(ctx, SaveMemoryParams{Category: "fact", Key: "", Value: "test"})
	if err == nil {
		t.Error("空标识应该返回错误")
	}

	_, err = SaveMemoryTool(ctx, SaveMemoryParams{Category: "fact", Key: "test", Value: ""})
	if err == nil {
		t.Error("空内容应该返回错误")
	}
}

func TestSaveMemoryTool_NoUserID(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := context.Background() // 无 AuthContext

	_, err := SaveMemoryTool(ctx, SaveMemoryParams{
		Category: "fact",
		Key:      "test",
		Value:    "test",
	})
	if err == nil {
		t.Error("无用户身份应该返回错误")
	}
}

func TestSaveMemoryTool_Overwrite(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	SaveMemoryTool(ctx, SaveMemoryParams{Category: "fact", Key: "project", Value: "旧项目"})
	SaveMemoryTool(ctx, SaveMemoryParams{Category: "fact", Key: "project", Value: "新项目"})

	got, _ := store.Get(ctx, "u1", "fact:project")
	if got != "新项目" {
		t.Errorf("应该覆盖旧值: got %q, want %q", got, "新项目")
	}
}

// --- RecallMemoryTool 测试 ---

func TestRecallMemoryTool_AllMemories(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	// 存入各类记忆
	store.Put(ctx, "u1", "fact:project", "在做Go项目")
	store.Put(ctx, "u1", "habit:work_hours", "通常9点上班")
	store.Put(ctx, "u1", "history:visited_paris", "2024年去过巴黎")

	result, err := RecallMemoryTool(ctx, RecallMemoryParams{})
	if err != nil {
		t.Fatalf("检索全部记忆失败: %v", err)
	}
	if result == "" {
		t.Error("应该返回记忆列表")
	}
	// 应该包含各类别
	if !contains(result, "事实") {
		t.Error("应该包含事实类别")
	}
	if !contains(result, "习惯") {
		t.Error("应该包含习惯类别")
	}
	if !contains(result, "历史") {
		t.Error("应该包含历史类别")
	}
}

func TestRecallMemoryTool_FilterByCategory(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	store.Put(ctx, "u1", "fact:project", "在做Go项目")
	store.Put(ctx, "u1", "habit:work_hours", "通常9点上班")

	result, err := RecallMemoryTool(ctx, RecallMemoryParams{Category: "fact"})
	if err != nil {
		t.Fatalf("按类别检索失败: %v", err)
	}
	if !contains(result, "事实") {
		t.Error("应该包含事实类别")
	}
	if contains(result, "习惯") {
		t.Error("不应包含习惯类别")
	}
}

func TestRecallMemoryTool_KeywordSearch(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	store.Put(ctx, "u1", "fact:project", "在做Go项目")
	store.Put(ctx, "u1", "fact:team", "10人团队")

	result, err := RecallMemoryTool(ctx, RecallMemoryParams{Query: "Go"})
	if err != nil {
		t.Fatalf("关键词搜索失败: %v", err)
	}
	if !contains(result, "Go") {
		t.Error("应该包含Go相关结果")
	}
	if contains(result, "10人团队") {
		t.Error("不应包含不匹配的结果")
	}
}

func TestRecallMemoryTool_EmptyResult(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	// 无记忆时搜索应该返回"暂无"
	result, err := RecallMemoryTool(ctx, RecallMemoryParams{})
	if err != nil {
		t.Fatalf("空结果检索失败: %v", err)
	}
	if !contains(result, "暂无") {
		t.Errorf("空存储应该提示暂无: got %q", result)
	}

	// 有记忆但关键词不匹配时应该返回"未找到"
	store.Put(ctx, "u1", "fact:project", "在做Go项目")
	result, err = RecallMemoryTool(ctx, RecallMemoryParams{Query: "不存在的关键词"})
	if err != nil {
		t.Fatalf("关键词搜索失败: %v", err)
	}
	if !contains(result, "未找到") {
		t.Errorf("无匹配结果应该提示未找到: got %q", result)
	}
}

func TestRecallMemoryTool_IncludesPreferences(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	// 存入偏好
	SavePreferenceTool(ctx, SavePreferenceParams{Category: "preferred_language", Value: "Python"})
	// 存入事实
	store.Put(ctx, "u1", "fact:project", "在做Go项目")

	// 按 preference 类别检索
	result, err := RecallMemoryTool(ctx, RecallMemoryParams{Category: "preference"})
	if err != nil {
		t.Fatalf("检索偏好失败: %v", err)
	}
	if !contains(result, "偏好") {
		t.Error("应该包含偏好类别")
	}
	if contains(result, "事实") {
		t.Error("不应包含事实类别")
	}
}

func TestRecallMemoryTool_NoUserID(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := context.Background()

	_, err := RecallMemoryTool(ctx, RecallMemoryParams{})
	if err == nil {
		t.Error("无用户身份应该返回错误")
	}
}

func TestRecallMemoryTool_EmptyStore(t *testing.T) {
	store := memory.NewInMemoryMemoryStore()
	SetPrefMemoryStore(store)
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{UserID: "u1"})

	result, err := RecallMemoryTool(ctx, RecallMemoryParams{})
	if err != nil {
		t.Fatalf("空存储检索失败: %v", err)
	}
	if !contains(result, "暂无") {
		t.Errorf("空存储应该提示暂无: got %q", result)
	}
}

// --- parseMemoryKey 测试 ---

func TestParseMemoryKey(t *testing.T) {
	tests := []struct {
		key       string
		wantCat   string
		wantID    string
	}{
		{"fact:project", "事实", "project"},
		{"habit:work_hours", "习惯", "work_hours"},
		{"history:visited_paris", "历史/背景", "visited_paris"},
		{"unknown_key", "", "unknown_key"},
		{"invalid:value", "", "invalid:value"},
	}

	for _, tt := range tests {
		cat, id := parseMemoryKey(tt.key)
		if cat != tt.wantCat {
			t.Errorf("parseMemoryKey(%q) category = %q, want %q", tt.key, cat, tt.wantCat)
		}
		if id != tt.wantID {
			t.Errorf("parseMemoryKey(%q) id = %q, want %q", tt.key, id, tt.wantID)
		}
	}
}

// --- 辅助函数 ---

func contains(s, substr string) bool {
	return len(s) >= len(substr) && (s == substr || len(s) > 0 && containsSubstr(s, substr))
}

func containsSubstr(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
