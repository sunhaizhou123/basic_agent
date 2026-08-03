package tools

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode"
)

type MemorySearchParams struct {
	Query    string `json:"query" jsonschema:"description=搜索查询，按记忆键和内容匹配"`
	Category string `json:"category,omitempty" jsonschema:"description=按类别筛选：fact、habit、history、preference 或 all"`
	Limit    int    `json:"limit,omitempty" jsonschema:"description=返回结果数，默认 10，最大 20"`
}

type managedMemorySearchResult struct {
	category string
	key      string
	content  string
	score    int
}

func (d *ToolDeps) MemorySearchTool(ctx context.Context, params MemorySearchParams) (string, error) {
	if d.MemoryService == nil {
		return "", fmt.Errorf("长期记忆服务未初始化")
	}
	query := strings.TrimSpace(params.Query)
	if query == "" {
		return "", fmt.Errorf("搜索查询不能为空")
	}
	userID := getUserIDFromCtx(ctx)
	if userID == "" {
		return "", fmt.Errorf("无法获取用户身份")
	}
	items, err := d.listManagedMemories(ctx, userID)
	if err != nil {
		return "", fmt.Errorf("读取长期记忆失败: %w", err)
	}
	terms := tokenizeManagedMemoryQuery(query)
	if len(terms) == 0 {
		return "", fmt.Errorf("搜索查询无有效关键词")
	}
	category := strings.ToLower(strings.TrimSpace(params.Category))
	var results []managedMemorySearchResult
	for _, item := range items {
		itemCategory := managedMemoryCategory(item)
		if category != "" && category != "all" && category != itemCategory {
			continue
		}
		key := managedMemoryDisplayKey(item)
		combined := strings.ToLower(key + " " + item.Content)
		score := 0
		for _, term := range terms {
			if strings.Contains(combined, term) {
				score++
			}
		}
		if score > 0 {
			results = append(results, managedMemorySearchResult{
				category: itemCategory, key: key, content: item.Content, score: score,
			})
		}
	}
	if len(results) == 0 {
		return fmt.Sprintf("未找到与 %q 相关的记忆", query), nil
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].score == results[j].score {
			return results[i].key < results[j].key
		}
		return results[i].score > results[j].score
	})
	limit := params.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 20 {
		limit = 20
	}
	if len(results) > limit {
		results = results[:limit]
	}
	var builder strings.Builder
	fmt.Fprintf(&builder, "找到 %d 条相关记忆：\n", len(results))
	for _, item := range results {
		fmt.Fprintf(&builder, "- [%s][匹配度 %d] %s: %s\n",
			memoryCategoryLabel(item.category), item.score, item.key, item.content,
		)
	}
	return strings.TrimSpace(builder.String()), nil
}

func tokenizeManagedMemoryQuery(query string) []string {
	var terms []string
	var builder strings.Builder
	flush := func() {
		if builder.Len() >= 2 {
			terms = append(terms, builder.String())
		}
		builder.Reset()
	}
	for _, character := range strings.ToLower(query) {
		switch {
		case unicode.Is(unicode.Han, character):
			flush()
			terms = append(terms, string(character))
		case unicode.IsLetter(character), unicode.IsDigit(character):
			builder.WriteRune(character)
		default:
			flush()
		}
	}
	flush()
	return terms
}
