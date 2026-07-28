package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// SaveMemoryParams 保存通用记忆参数
type SaveMemoryParams struct {
	Category string `json:"category" jsonschema:"description=记忆类别：fact(事实), habit(习惯), history(历史/背景)"`
	Key      string `json:"key" jsonschema:"description=记忆标识（英文），如 project, work_hours, visited_paris"`
	Value    string `json:"value" jsonschema:"description=记忆内容，如 我在做项目X, 通常9点上班, 2024年去过巴黎"`
}

// allowedCategories 允许的记忆类别
var allowedCategories = map[string]string{
	"fact":    "事实",
	"habit":   "习惯",
	"history": "历史/背景",
}

// RecallMemoryParams 检索记忆参数
type RecallMemoryParams struct {
	Category string `json:"category,omitempty" jsonschema:"description=按类别筛选：fact, habit, history, preference, 或 all（留空返回全部）"`
	Query    string `json:"query,omitempty" jsonschema:"description=搜索关键词（模糊匹配记忆键或值），留空返回该类别全部"`
}

// SaveMemoryTool 保存通用记忆到长期存储
// 使用键前缀约定：fact:<key>, habit:<key>, history:<key>
// 与 preferences JSON blob 共存于同一 MemoryStore
func SaveMemoryTool(ctx context.Context, p SaveMemoryParams) (string, error) {
	if prefMemoryStore == nil {
		return "", fmt.Errorf("记忆存储未初始化")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}

	// 校验类别
	if p.Category == "" {
		return "", fmt.Errorf("记忆类别不能为空，可选：fact(事实), habit(习惯), history(历史/背景)")
	}
	if _, ok := allowedCategories[p.Category]; !ok {
		return "", fmt.Errorf("不支持的类别 %q，可选：fact(事实), habit(习惯), history(历史/背景)", p.Category)
	}
	if p.Key == "" {
		return "", fmt.Errorf("记忆标识不能为空")
	}
	if p.Value == "" {
		return "", fmt.Errorf("记忆内容不能为空")
	}

	// 构建存储键：category:key
	storageKey := p.Category + ":" + p.Key

	if err := prefMemoryStore.Put(ctx, userID, storageKey, p.Value); err != nil {
		return "", fmt.Errorf("保存记忆失败: %w", err)
	}

	categoryCN := allowedCategories[p.Category]
	return fmt.Sprintf("已保存%s: %s = %s (存储键: %s)", categoryCN, p.Key, p.Value, storageKey), nil
}

// RecallMemoryTool 检索用户的长期记忆
// 支持按类别筛选和关键词搜索
func RecallMemoryTool(ctx context.Context, p RecallMemoryParams) (string, error) {
	if prefMemoryStore == nil {
		return "", fmt.Errorf("记忆存储未初始化")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}

	// 获取全部记忆
	allMemories, err := prefMemoryStore.List(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("检索记忆失败: %w", err)
	}
	if len(allMemories) == 0 {
		return "暂无记忆记录", nil
	}

	return filterAndFormatMemories(allMemories, p.Category, p.Query), nil
}

// filterAndFormatMemories 过滤并格式化记忆（供 RecallMemoryTool 和 AdminRecallMemoryTool 共用）
func filterAndFormatMemories(allMemories map[string]string, category, query string) string {
	type memoryEntry struct {
		key   string
		value string
	}
	groups := make(map[string][]memoryEntry) // key: 类别名, value: 条目列表

	for k, v := range allMemories {
		if k == "preferences" {
			// 偏好特殊处理：解析 JSON 并展开
			if category == "" || category == "all" || category == "preference" {
				groups["偏好"] = append(groups["偏好"], memoryEntry{key: "preferences", value: v})
			}
			continue
		}

		// 解析前缀
		cat, id := parseMemoryKey(k)
		if cat == "" {
			// 无前缀的键，归入"其他"
			cat = "其他"
			id = k
		}

		// 按类别过滤
		if category != "" && category != "all" {
			if cat != categoryPrefixToCN(category) {
				continue
			}
		}

		groups[cat] = append(groups[cat], memoryEntry{key: id, value: v})
	}

	// 关键词过滤
	if query != "" {
		q := strings.ToLower(query)
		for cat, entries := range groups {
			var filtered []memoryEntry
			for _, e := range entries {
				if strings.Contains(strings.ToLower(e.key), q) ||
					strings.Contains(strings.ToLower(e.value), q) {
					filtered = append(filtered, e)
				}
			}
			if len(filtered) > 0 {
				groups[cat] = filtered
			} else {
				delete(groups, cat)
			}
		}
	}

	if len(groups) == 0 {
		return "未找到匹配的记忆"
	}

	// 格式化输出：按类别分组
	var catNames []string
	for cat := range groups {
		catNames = append(catNames, cat)
	}
	sort.Strings(catNames)

	var sb strings.Builder
	for _, cat := range catNames {
		entries := groups[cat]
		fmt.Fprintf(&sb, "【%s】\n", cat)
		for _, e := range entries {
			if cat == "偏好" && e.key == "preferences" {
				// 偏好 JSON 展开
				sb.WriteString(formatPreferencesJSON(e.value))
			} else {
				fmt.Fprintf(&sb, "- %s: %s\n", e.key, e.value)
			}
		}
	}

	return sb.String()
}

// parseMemoryKey 解析记忆键，返回（类别中文名, 标识）
// "fact:project" → ("事实", "project")
// "unknown_key" → ("", "unknown_key")
func parseMemoryKey(k string) (category, id string) {
	prefix, id, found := strings.Cut(k, ":")
	if !found {
		return "", k
	}

	cnMap := map[string]string{
		"fact":    "事实",
		"habit":   "习惯",
		"history": "历史/背景",
	}
	if cn, ok := cnMap[prefix]; ok {
		return cn, id
	}
	return "", k
}

// categoryPrefixToCN 将英文类别前缀转为中文名
func categoryPrefixToCN(prefix string) string {
	m := map[string]string{
		"fact":       "事实",
		"habit":      "习惯",
		"history":    "历史/背景",
		"preference": "偏好",
	}
	if cn, ok := m[prefix]; ok {
		return cn
	}
	return prefix
}

// formatPreferencesJSON 将偏好 JSON 字符串格式化为可读列表
func formatPreferencesJSON(jsonStr string) string {
	var prefs map[string]string
	if err := json.Unmarshal([]byte(jsonStr), &prefs); err != nil {
		return "  (偏好解析失败)\n"
	}
	keys := make([]string, 0, len(prefs))
	for k := range prefs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	for _, k := range keys {
		fmt.Fprintf(&sb, "- %s: %s\n", k, prefs[k])
	}
	return sb.String()
}
