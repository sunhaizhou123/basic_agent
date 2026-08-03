package tools

import (
	"context"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// WebSearchParams 网页搜索参数
type WebSearchParams struct {
	Query          string   `json:"query" jsonschema:"description=搜索关键词"`
	AllowedDomains []string `json:"allowed_domains,omitempty" jsonschema:"description=限定搜索域名"`
	BlockedDomains []string `json:"blocked_domains,omitempty" jsonschema:"description=排除搜索域名"`
}

// WebSearchTool 执行网页搜索（使用百度），带重试和降级处理
func WebSearchTool(ctx context.Context, p WebSearchParams) (string, error) {
	const maxRetries = 2
	client := &http.Client{Timeout: 15 * time.Second}

	searchURL := fmt.Sprintf("https://www.baidu.com/s?wd=%s&rn=10", url.QueryEscape(p.Query))

	var results []searchResult
	for attempt := 0; attempt <= maxRetries; attempt++ {
		// Check for context cancellation before each attempt
		select {
		case <-ctx.Done():
			return fmt.Sprintf("搜索已取消: %s", ctx.Err().Error()), nil
		default:
		}

		req, err := http.NewRequestWithContext(ctx, "GET", searchURL, nil)
		if err != nil {
			return fmt.Sprintf("创建请求失败: %s", err.Error()), nil
		}
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
		req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.8")

		resp, err := client.Do(req)
		if err != nil {
			if attempt < maxRetries {
				time.Sleep(time.Duration(attempt+1)*time.Second + time.Duration(rand.Intn(500))*time.Millisecond)
				continue
			}
			return fmt.Sprintf("搜索请求失败: %s", err.Error()), nil
		}

		body, err := io.ReadAll(io.LimitReader(resp.Body, 1024*1024))
		resp.Body.Close()
		if err != nil {
			if attempt < maxRetries {
				time.Sleep(time.Duration(attempt+1)*time.Second + time.Duration(rand.Intn(500))*time.Millisecond)
				continue
			}
			return fmt.Sprintf("读取搜索结果失败: %s", err.Error()), nil
		}

		htmlStr := string(body)

		// 检测百度安全验证/验证码页面
		if strings.Contains(htmlStr, "安全验证") || strings.Contains(htmlStr, "验证码") {
			if attempt < maxRetries {
				time.Sleep(time.Duration(attempt+1)*time.Second + time.Duration(rand.Intn(500))*time.Millisecond)
				continue
			}
			return "百度搜索触发安全验证，请稍后再试或减少搜索频率", nil
		}

		// 使用安全解析（捕获 panic 防止畸形 HTML 崩溃）
		results = safeParseBaiduResults(htmlStr)
		if len(results) > 0 {
			break
		}

		// 解析无结果，重试
		if attempt < maxRetries {
			time.Sleep(time.Duration(attempt+1)*time.Second + time.Duration(rand.Intn(500))*time.Millisecond)
			continue
		}
	}

	if len(p.AllowedDomains) > 0 {
		results = filterByDomains(results, p.AllowedDomains, true)
	}
	if len(p.BlockedDomains) > 0 {
		results = filterByDomains(results, p.BlockedDomains, false)
	}

	if len(results) == 0 {
		return fmt.Sprintf("搜索 %q 未找到结果，请尝试更换关键词", p.Query), nil
	}
	if len(results) > 10 {
		results = results[:10]
	}

	var sb strings.Builder
	for i, r := range results {
		// 跳过百度重定向 URL（信息量为零且污染上下文）
		displayURL := r.URL
		if strings.Contains(displayURL, "baidu.com/link?") || strings.Contains(displayURL, "baidu.com/s?") {
			displayURL = ""
		}
		if displayURL != "" {
			fmt.Fprintf(&sb, "%d. %s\n   %s\n   %s\n", i+1, r.Title, displayURL, r.Snippet)
		} else {
			fmt.Fprintf(&sb, "%d. %s\n   %s\n", i+1, r.Title, r.Snippet)
		}
	}
	return sb.String(), nil
}

type searchResult struct {
	Title   string
	URL     string
	Snippet string
}

// safeParseBaiduResults 安全解析百度搜索结果，捕获 panic 防止畸形 HTML 崩溃
func safeParseBaiduResults(html string) (results []searchResult) {
	defer func() {
		if r := recover(); r != nil {
			results = nil
		}
	}()
	return parseBaiduResults(html)
}

// parseBaiduResults 解析百度搜索结果 HTML
// 百度搜索结果的核心结构：标题在 <h3><a> 中，摘要和真实 URL 在 <h3> 之后的区域
func parseBaiduResults(html string) []searchResult {
	var results []searchResult

	// 按 <h3 切分，定位每个结果标题块
	h3Parts := strings.Split(html, "<h3")
	for _, part := range h3Parts[1:] {
		r := searchResult{}

		// 定位 </h3> 边界
		h3Close := strings.Index(part, "</h3>")
		if h3Close < 0 {
			continue
		}
		h3Block := part[:h3Close]

		// 跳过无链接的块（导航/推广等）
		if !strings.Contains(h3Block, `href="`) {
			continue
		}

		// 提取 href
		hrefIdx := strings.Index(h3Block, `href="`)
		if hrefIdx >= 0 {
			afterHref := h3Block[hrefIdx+6:]
			end := strings.Index(afterHref, `"`)
			if end >= 0 {
				r.URL = afterHref[:end]
			}
		}

		// 提取标题文本（<a>...</a> 内的文字）
		aClose := strings.Index(h3Block, "</a>")
		if aClose >= 0 {
			aOpenEnd := strings.LastIndex(h3Block[:aClose], ">")
			if aOpenEnd >= 0 {
				r.Title = strings.TrimSpace(htmlToTextSimple(h3Block[aOpenEnd+1 : aClose]))
			}
		}

		if r.Title == "" {
			continue
		}

		// 从 <h3> 之后的区域提取摘要和真实 URL
		afterH3 := part[h3Close+5:]
		// 限定搜索窗口：到下一个 <h3 或 3000 字符
		windowEnd := strings.Index(afterH3, "<h3")
		if windowEnd > 0 && windowEnd < 3000 {
			afterH3 = afterH3[:windowEnd]
		} else if len(afterH3) > 3000 {
			afterH3 = afterH3[:3000]
		}

		// 尝试提取百度显示的真实 URL（如 "www.example.com"）
		if realURL := extractVisibleURL(afterH3); realURL != "" {
			r.URL = realURL
		}
		// 如果没提取到真实 URL 且当前是百度重定向链接，保留重定向链接（仍然可用）

		// 提取摘要
		r.Snippet = extractBaiduSnippet(afterH3)

		results = append(results, r)
	}

	return results
}

// extractVisibleURL 从百度结果块中提取真实 URL
// 百度会在搜索结果中显示真实域名文本，如 "www.example.com"
func extractVisibleURL(block string) string {
	// 百度展示真实 URL 的常见 class 名
	markers := []string{
		`class="c-showurl"`,
		`class="showurl"`,
		`class="c-color-gray"`,
	}

	for _, marker := range markers {
		idx := strings.Index(block, marker)
		if idx < 0 {
			continue
		}
		// 找到标签内容
		openEnd := strings.Index(block[idx:], ">")
		if openEnd < 0 {
			continue
		}
		closeIdx := strings.Index(block[idx+openEnd:], "</")
		if closeIdx < 0 {
			continue
		}

		visibleURL := htmlToTextSimple(block[idx+openEnd+1 : idx+openEnd+closeIdx])
		visibleURL = strings.TrimSpace(visibleURL)
		visibleURL = strings.TrimSuffix(visibleURL, "/...")
		visibleURL = strings.TrimSuffix(visibleURL, "...")

		// 必须包含点号且不是百度自身域名
		if strings.Contains(visibleURL, ".") && !strings.Contains(visibleURL, "baidu.com") {
			if !strings.HasPrefix(visibleURL, "http") {
				return "https://" + visibleURL
			}
			return visibleURL
		}
	}

	return ""
}

// extractBaiduSnippet 从百度结果块中提取摘要文本
func extractBaiduSnippet(block string) string {
	// 尝试匹配百度常见的摘要 class
	snippetMarkers := []string{
		`class="c-abstract"`,
		`class="content-right_`,
		`class="c-span-last`,
	}

	for _, marker := range snippetMarkers {
		idx := strings.Index(block, marker)
		if idx < 0 {
			continue
		}
		tagStart := strings.LastIndex(block[:idx], ">")
		if tagStart < 0 {
			tagStart = idx
		}
		// 查找闭合标签
		closeIdx := -1
		for _, closeTag := range []string{"</span>", "</div>", "</p>"} {
			if ci := strings.Index(block[idx:], closeTag); ci >= 0 {
				if closeIdx < 0 || ci < closeIdx {
					closeIdx = ci
				}
			}
		}
		if closeIdx >= 0 {
			snippet := htmlToTextSimple(block[tagStart+1 : idx+closeIdx])
			snippet = strings.TrimSpace(snippet)
			if len(snippet) > 10 {
				if len(snippet) > 300 {
					snippet = snippet[:300]
				}
				return snippet
			}
		}
	}

	// 回退：去除所有标签，找最长文本段
	text := htmlToTextSimple(block)
	text = strings.TrimSpace(text)
	lines := strings.Split(text, "\n")
	bestLine := ""
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if len(line) > len(bestLine) && len(line) > 15 {
			if !strings.HasPrefix(line, "http") && !strings.Contains(line, "©") {
				bestLine = line
			}
		}
	}
	if len(bestLine) > 300 {
		bestLine = bestLine[:300]
	}
	return bestLine
}

func filterByDomains(results []searchResult, domains []string, allow bool) []searchResult {
	var filtered []searchResult
	for _, r := range results {
		u, err := url.Parse(r.URL)
		if err != nil {
			continue
		}
		host := u.Hostname()
		matched := false
		for _, d := range domains {
			if host == d || strings.HasSuffix(host, "."+d) {
				matched = true
				break
			}
		}
		if matched == allow {
			filtered = append(filtered, r)
		}
	}
	return filtered
}

// htmlToTextSimple 简单去除 HTML 标签
func htmlToTextSimple(s string) string {
	var result strings.Builder
	inTag := false
	for _, r := range s {
		if r == '<' {
			inTag = true
			continue
		}
		if r == '>' {
			inTag = false
			continue
		}
		if !inTag {
			result.WriteRune(r)
		}
	}
	return result.String()
}
