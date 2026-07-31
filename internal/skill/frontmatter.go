package skill

import (
	"bytes"
	"fmt"
	"strings"

	"github.com/goccy/go-yaml"
)

// ParseFrontmatter 解析包含 YAML frontmatter 的 Markdown 内容。
// 返回 frontmatter 键值对、Markdown 正文和可能的错误。
// 支持格式：
//
//	---
//	name: architect
//	description: "描述"
//	---
//	Markdown 正文
//
// 无 frontmatter 时返回空 map 和全部内容作为 body。
func ParseFrontmatter(raw string) (map[string]any, string, error) {
	content := raw

	// 去除 UTF-8 BOM（Windows 兼容）
	content = strings.TrimPrefix(content, "\xEF\xBB\xBF")

	// 检测 frontmatter：以 --- 开头，后面紧跟换行
	if !strings.HasPrefix(content, "---") {
		return map[string]any{}, content, nil
	}

	// 跳过开头的 ---
	rest := content[3:]

	// --- 后面必须紧跟换行
	if len(rest) == 0 {
		return map[string]any{}, content, nil
	}
	if rest[0] != '\n' && rest[0] != '\r' {
		return map[string]any{}, content, nil
	}

	// 查找结束的 ---
	before, after, found := strings.Cut(rest, "\n---")
	if !found {
		// 没有结束标记，不是有效的 frontmatter
		return map[string]any{}, content, nil
	}

	fmBytes := []byte(before)
	body := after

	// 去除 body 开头的换行
	body = strings.TrimPrefix(body, "\n")
	body = strings.TrimPrefix(body, "\r\n")

	// 解析 YAML
	var fm map[string]any
	if len(fmBytes) == 0 {
		return map[string]any{}, body, nil
	}

	if err := yaml.Unmarshal(fmBytes, &fm); err != nil {
		return nil, "", fmt.Errorf("解析 frontmatter YAML 失败: %w", err)
	}

	if fm == nil {
		fm = map[string]any{}
	}

	return fm, body, nil
}

// toStringSlice 将 frontmatter 中的 allowed-tools 字段统一转为 []string。
// 支持单个字符串和字符串列表两种 YAML 写法。
func toStringSlice(val any) []string {
	if val == nil {
		return nil
	}
	switch v := val.(type) {
	case string:
		if v == "" {
			return nil
		}
		return []string{v}
	case []any:
		result := make([]string, 0, len(v))
		for _, item := range v {
			s, ok := item.(string)
			if ok && s != "" {
				result = append(result, s)
			}
		}
		return result
	default:
		return nil
	}
}

// toString 安全地将 any 转为 string。
func toString(val any) string {
	if val == nil {
		return ""
	}
	switch v := val.(type) {
	case string:
		return v
	default:
		// YAML 可能解析为 float64 等类型，用 fmt 兜底
		s := fmt.Sprintf("%v", v)
		return s
	}
}

// frontmatterTrimSpace 去除 frontmatter 内容两端空白和 BOM。
func frontmatterTrimSpace(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	data = bytes.TrimSpace(data)
	return data
}
