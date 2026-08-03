package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// GlobParams 文件模式匹配参数
type GlobParams struct {
	Pattern string `json:"pattern" jsonschema:"description=glob 匹配模式 如 **/*.go"`
	Path    string `json:"path,omitempty" jsonschema:"description=搜索目录，默认当前目录"`
}

// GlobTool 按 glob 模式匹配文件，返回按修改时间排序的文件路径
// 错误以字符串返回（error=nil），让 LLM 收到反馈可调整策略，避免 agent 崩溃
func GlobTool(ctx context.Context, p GlobParams) (string, error) {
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

	var matches []string
	err = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil // 跳过不可访问的目录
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
			if skipDirs[info.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			rel = path
		}
		matched, _ := filepath.Match(p.Pattern, filepath.Base(rel))
		// 也尝试匹配完整相对路径（支持 **/*.go 这样的模式）
		if !matched {
			matched, _ = filepath.Match(p.Pattern, rel)
		}
		// 简单的 ** 支持递归匹配
		if !matched && strings.Contains(p.Pattern, "**") {
			globParts := strings.SplitN(p.Pattern, "**", 2)
			if len(globParts) == 2 {
				suffix := strings.TrimPrefix(globParts[1], "/")
				suffix = strings.TrimPrefix(suffix, string(filepath.Separator))
				matched, _ = filepath.Match(suffix, filepath.Base(rel))
			}
		}
		if matched {
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		return fmt.Sprintf("遍历目录失败: %s", err.Error()), nil
	}

	// 按修改时间排序
	sort.Slice(matches, func(i, j int) bool {
		fi, errI := os.Stat(matches[i])
		fj, errJ := os.Stat(matches[j])
		if errI != nil || errJ != nil {
			// If either file disappeared, put the accessible one first
			return errI == nil && errJ != nil
		}
		return fi.ModTime().After(fj.ModTime())
	})

	if len(matches) == 0 {
		return fmt.Sprintf("未找到匹配 %q 的文件", p.Pattern), nil
	}

	// 限制输出数量
	if len(matches) > 100 {
		total := len(matches)
		matches = matches[:100]
		return strings.Join(matches, "\n") + fmt.Sprintf("\n... (共 %d 个文件，仅显示前 100 个)", total), nil
	}
	return strings.Join(matches, "\n"), nil
}

// fileInfo 用于排序的辅助结构
type fileInfo struct {
	path    string
	modTime time.Time
}
