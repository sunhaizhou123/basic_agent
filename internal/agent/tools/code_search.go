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

// CodeSearchParams 代码上下文搜索参数
type CodeSearchParams struct {
	Pattern         string `json:"pattern" jsonschema:"description=正则表达式搜索模式"`
	Path            string `json:"path,omitempty" jsonschema:"description=搜索路径，默认当前目录"`
	Glob            string `json:"glob,omitempty" jsonschema:"description=文件过滤模式 如 *.go"`
	ContextLines    int    `json:"context_lines,omitempty" jsonschema:"description=显示匹配行上下文的行数，默认3"`
	CaseInsensitive bool   `json:"case_insensitive,omitempty" jsonschema:"description=是否忽略大小写"`
}

// CodeSearchTool 在文件内容中搜索匹配文本，并显示上下文行（类似 grep -C）
// 与 GrepTool 只输出单行匹配不同，CodeSearchTool 输出匹配行及前后 N 行上下文，
// 便于理解代码语义，无需额外 read 调用。
func CodeSearchTool(ctx context.Context, p CodeSearchParams) (string, error) {
	if p.Pattern == "" {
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

	safe, err := safePath(ctx, root)
	if err != nil {
		return fmt.Sprintf("路径校验失败: %s", err.Error()), nil
	}
	root = safe

	contextLines := p.ContextLines
	if contextLines <= 0 {
		contextLines = 3
	}

	var re *regexp.Regexp
	if p.CaseInsensitive {
		re, err = regexp.Compile("(?i)" + p.Pattern)
	} else {
		re, err = regexp.Compile(p.Pattern)
	}
	if err != nil {
		return fmt.Sprintf("正则表达式编译失败: %s", err.Error()), nil
	}

	globPattern := p.Glob
	if globPattern == "" {
		globPattern = "**/*"
	}

	var blocks []string
	totalMatches := 0
	matchedFiles := 0

	err = filepath.Walk(root, func(path string, info os.FileInfo, walkErr error) error {
		if walkErr != nil {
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
			// 跳过隐藏目录和常见忽略目录
			base := filepath.Base(path)
			if skipDirs[base] || strings.HasPrefix(base, ".") {
				return filepath.SkipDir
			}
			return nil
		}

		// glob 过滤
		if globPattern != "**/*" {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				return nil
			}
			matched, matchErr := filepath.Match(globPattern, filepath.Base(rel))
			if matchErr != nil || !matched {
				// 尝试用 ** 匹配完整相对路径
				matched2, matchErr2 := doubleStarMatch(globPattern, rel)
				if matchErr2 != nil || !matched2 {
					return nil
				}
			}
		}

		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return nil
		}
		if isBinary(data) {
			return nil
		}

		// 读取全部行
		f, openErr := os.Open(path)
		if openErr != nil {
			return nil
		}
		defer f.Close()

		if _, seekErr := f.Seek(0, 0); seekErr != nil {
			return nil
		}

		var lines []string
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
		}

		rel, _ := filepath.Rel(root, path)

		// 找到匹配行索引
		var matchIndices []int
		for i, line := range lines {
			if re.MatchString(line) {
				matchIndices = append(matchIndices, i)
			}
		}

		if len(matchIndices) == 0 {
			return nil
		}

		matchedFiles++
		totalMatches += len(matchIndices)

		// 合并重叠的上下文区间
		merged := mergeContextRanges(len(lines), matchIndices, contextLines)

		for _, rng := range merged {
			var sb strings.Builder
			for i := rng.start; i <= rng.end; i++ {
				prefix := "  "
				isMatch := false
				for _, mi := range matchIndices {
					if mi == i {
						isMatch = true
						break
					}
				}
				if isMatch {
					prefix = ">>"
				}
				fmt.Fprintf(&sb, "%s%s:%d: %s\n", prefix, rel, i+1, lines[i])
			}
			blocks = append(blocks, sb.String())
		}

		return nil
	})
	if err != nil {
		return fmt.Sprintf("搜索失败: %s", err.Error()), nil
	}

	if len(blocks) == 0 {
		return fmt.Sprintf("未找到匹配 %q 的内容", p.Pattern), nil
	}

	// 限制输出
	if len(blocks) > 30 {
		blocks = blocks[:30]
	}

	var result strings.Builder
	fmt.Fprintf(&result, "在 %d 个文件中找到 %d 处匹配（上下文 %d 行）：\n", matchedFiles, totalMatches, contextLines)
	result.WriteString(strings.Join(blocks, "\n"))
	return result.String(), nil
}

// contextRange 表示一个合并后的上下文区间
type contextRange struct {
	start int
	end   int
}

// mergeContextRanges 合并重叠或相邻的上下文区间
func mergeContextRanges(totalLines int, matchIndices []int, contextLines int) []contextRange {
	if len(matchIndices) == 0 {
		return nil
	}

	// 为每个匹配行生成上下文区间
	ranges := make([]contextRange, 0, len(matchIndices))
	for _, idx := range matchIndices {
		start := idx - contextLines
		if start < 0 {
			start = 0
		}
		end := idx + contextLines
		if end >= totalLines {
			end = totalLines - 1
		}
		ranges = append(ranges, contextRange{start, end})
	}

	// 合并重叠或相邻区间
	merged := []contextRange{ranges[0]}
	for i := 1; i < len(ranges); i++ {
		last := &merged[len(merged)-1]
		if ranges[i].start <= last.end+1 {
			// 重叠或相邻，合并
			if ranges[i].end > last.end {
				last.end = ranges[i].end
			}
		} else {
			merged = append(merged, ranges[i])
		}
	}

	return merged
}

// doubleStarMatch 简单的 ** glob 匹配
func doubleStarMatch(pattern, path string) (bool, error) {
	// 如果 pattern 不含 **，回退到 filepath.Match
	if !strings.Contains(pattern, "**") {
		return filepath.Match(pattern, path)
	}

	// 将 ** 替换为可匹配任意深度的模式
	// 简单实现：按 ** 分割，检查各段是否按顺序出现在 path 中
	parts := strings.SplitN(pattern, "**", 2)
	if len(parts) != 2 {
		return filepath.Match(pattern, path)
	}

	prefix := parts[0]
	suffix := parts[1]

	// 检查前缀
	if prefix != "" && prefix != "/" {
		if !strings.HasPrefix(path, prefix) {
			return false, nil
		}
		path = path[len(prefix):]
	}

	// 检查后缀
	if suffix != "" && suffix != "/" {
		if !strings.HasSuffix(path, suffix) {
			return false, nil
		}
	}

	return true, nil
}
