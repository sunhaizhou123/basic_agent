package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"basic_agent/internal/memory"
)

// SavePreferenceParams 记录或更新用户偏好参数
type SavePreferenceParams struct {
	Category string `json:"category" jsonschema:"description=偏好类别（英文标识），如 preferred_language, preferred_style, dietary_preference, communication_style, preferred_framework, preferred_output_format"`
	Value    string `json:"value" jsonschema:"description=偏好值，如 Python, 简洁, 不吃辣"`
}

// ListPreferenceParams 查看偏好参数（无实质参数，用于 InferTool 签名）
type ListPreferenceParams struct{}

// prefMemoryStore 全局偏好存储（由 main.go 通过 SetPrefMemoryStore 注入）
var prefMemoryStore memory.MemoryStore

// SetPrefMemoryStore 设置偏好存储（由 main.go 初始化时调用）
func SetPrefMemoryStore(s memory.MemoryStore) {
	prefMemoryStore = s
}

// SavePreferenceTool 记录或更新用户偏好
// 读取已有 preferences JSON，合并新偏好，写回 MemoryStore
func SavePreferenceTool(ctx context.Context, p SavePreferenceParams) (string, error) {
	if prefMemoryStore == nil {
		return "偏好存储未初始化", nil
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "无法获取用户身份", nil
	}
	if p.Category == "" || p.Value == "" {
		return "类别和偏好值不能为空", nil
	}

	// 读取已有偏好
	existing := map[string]string{}
	raw, _ := prefMemoryStore.Get(ctx, userID, "preferences")
	if raw != "" {
		_ = json.Unmarshal([]byte(raw), &existing) // 解析失败则从空 map 开始
	}

	// 合并：新值覆盖旧值
	existing[p.Category] = p.Value

	// 写回
	merged, err := json.Marshal(existing)
	if err != nil {
		return fmt.Sprintf("序列化偏好失败: %s", err.Error()), nil
	}
	if err := prefMemoryStore.Put(ctx, userID, "preferences", string(merged)); err != nil {
		return fmt.Sprintf("保存偏好失败: %s", err.Error()), nil
	}

	return fmt.Sprintf("用户 %s 已记录偏好: %s = %s\n当前偏好: %s", userID, p.Category, p.Value, string(merged)), nil
}

// ListPreferenceTool 查看当前用户的已记录偏好
func ListPreferenceTool(ctx context.Context, _ ListPreferenceParams) (string, error) {
	if prefMemoryStore == nil {
		return "偏好存储未初始化", nil
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "无法获取用户身份", nil
	}

	raw, _ := prefMemoryStore.Get(ctx, userID, "preferences")
	if raw == "" {
		return "暂无偏好记录", nil
	}

	prefs := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &prefs); err != nil {
		return fmt.Sprintf("解析偏好失败: %s", err.Error()), nil
	}

	if len(prefs) == 0 {
		return "暂无偏好记录", nil
	}

	// 按类别排序输出
	keys := make([]string, 0, len(prefs))
	for k := range prefs {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("用户 %s 的偏好:\n", userID))
	for _, k := range keys {
		sb.WriteString(fmt.Sprintf("- %s: %s\n", k, prefs[k]))
	}
	return sb.String(), nil
}
