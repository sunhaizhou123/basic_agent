package tools

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// GrepParams 文件内容搜索参数
type GrepParams struct {
	Pattern         string `json:"pattern" jsonschema:"description=正则表达式搜索模式"`
	Path            string `json:"path,omitempty" jsonschema:"description=搜索路径，默认当前目录"`
	Glob            string `json:"glob,omitempty" jsonschema:"description=文件过滤模式 如 *.go"`
	OutputMode      string `json:"output_mode,omitempty" jsonschema:"description=输出模式: content/files_with_matches/count 默认content"`
	CaseInsensitive bool   `json:"case_insensitive,omitempty" jsonschema:"description=是否忽略大小写"`
}

// GrepTool 在文件内容中搜索匹配的文本
// 错误以字符串返回（error=nil），让 LLM 收到反馈可调整策略，避免 agent 崩溃
func GrepTool(ctx context.Context, p GrepParams) (string, error) {
	pattern := p.Pattern
	if pattern == "" {
		return "搜索模式不能为空", nil
	}

	root := p.Path
	if root == "" {
		var err error
		root, err = os.Getwd()
		if err != nil {
			return fmt.Sprintf("无法获取当前工作目录: %s", err.Error()), nil
		}
	}
	// 默认路径和显式路径都必须经过同一安全边界。
	safe, err := safePath(ctx, root)
	if err != nil {
		return fmt.Sprintf("路径校验失败: %s", err.Error()), nil
	}
	root = safe

	outputMode := p.OutputMode
	if outputMode == "" {
		outputMode = "content"
	}

	var re *regexp.Regexp
	if p.CaseInsensitive {
		re, err = regexp.Compile("(?i)" + pattern)
	} else {
		re, err = regexp.Compile(pattern)
	}
	if err != nil {
		return fmt.Sprintf("正则表达式编译失败: %s", err.Error()), nil
	}

	var matchedFiles []string
	var contentLines []string
	matchCount := 0

	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		checkedPath, safeErr := safePath(ctx, path)
		if safeErr != nil {
			if info != nil && info.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		path = checkedPath
		if info.IsDir() {
			return nil
		}

		// 跳过二进制文件和隐藏目录
		if strings.HasPrefix(path, ".git") || strings.HasPrefix(path, "vendor") {
			return nil
		}

		data, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		if isBinary(data) {
			return nil
		}

		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()

		// 回到文件开头
		if _, err := f.Seek(0, 0); err != nil {
			return nil
		}

		scanner := bufio.NewScanner(f)
		lineNum := 0
		fileHasMatch := false
		var lines []string

		for scanner.Scan() {
			lineNum++
			text := scanner.Text()
			if re.MatchString(text) {
				matchCount++
				fileHasMatch = true
				if outputMode == "content" {
					rel, _ := filepath.Rel(root, path)
					prefix := fmt.Sprintf("%s:%d:", rel, lineNum)
					lines = append(lines, prefix+text)
				}
			}
		}

		if fileHasMatch {
			matchedFiles = append(matchedFiles, path)
			contentLines = append(contentLines, lines...)
		}
		return nil
	})
	if err != nil {
		return fmt.Sprintf("搜索失败: %s", err.Error()), nil
	}

	switch outputMode {
	case "files_with_matches":
		if len(matchedFiles) == 0 {
			return "未找到匹配文件", nil
		}
		return strings.Join(matchedFiles, "\n"), nil
	case "count":
		return fmt.Sprintf("匹配 %d 处，涉及 %d 个文件", matchCount, len(matchedFiles)), nil
	default: // content
		if len(contentLines) == 0 {
			return fmt.Sprintf("未找到匹配 %q 的内容", p.Pattern), nil
		}
		// 限制最多20条，避免LLM原样输出大量结果
		if len(contentLines) > 20 {
			contentLines = contentLines[:20]
		}
		summary := fmt.Sprintf("在 %d 个文件中找到 %d 处匹配，以下为前 %d 条结果：\n",
			len(matchedFiles), matchCount, len(contentLines))
		summary += strings.Join(contentLines, "\n")
		return summary, nil
	}
}

// isBinary 检测数据是否为二进制（含 NULL 字节则视为二进制）
func isBinary(data []byte) bool {
	for _, b := range data {
		if b == 0 {
			return true
		}
	}
	return false
}

// skipDirs 遍历文件时跳过的目录名
var skipDirs = map[string]bool{
	".git": true, "vendor": true, "node_modules": true, "__pycache__": true,
}
