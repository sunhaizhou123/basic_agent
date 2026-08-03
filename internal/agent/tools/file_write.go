package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const maxBatchWriteFiles = 64

// WriteParams 写入文件参数
type WriteParams struct {
	FilePath string `json:"file_path" jsonschema:"description=文件路径"`
	Content  string `json:"content" jsonschema:"description=写入内容"`
}

// BatchWriteFile describes one file in an exact, approval-bound batch.
type BatchWriteFile struct {
	FilePath string `json:"file_path" jsonschema:"description=文件绝对路径"`
	Content  string `json:"content" jsonschema:"description=写入内容"`
}

// BatchWriteParams groups all files for one project/task into one Tool Call so
// the user can review and approve the complete file set once.
type BatchWriteParams struct {
	Files []BatchWriteFile `json:"files" jsonschema:"description=本次任务需要一次性写入的全部文件"`
}

// WriteTool 创建或覆盖文件（HITL Required，由框架 hitlTool 包装层统一拦截）
// 错误以字符串返回（error=nil），让 LLM 收到反馈可调整策略，避免 agent 崩溃
func WriteTool(ctx context.Context, p WriteParams) (string, error) {
	fp, err := safePath(ctx, p.FilePath)
	if err != nil {
		return fmt.Sprintf("路径校验失败: %s", err.Error()), nil
	}

	// 确保目录存在
	dir := filepath.Dir(fp)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Sprintf("创建目录失败: %s", err.Error()), nil
	}

	// Write to temp file first, then rename for atomic replacement to avoid
	// corruption on crash.
	tmp := fp + ".tmp"
	if err := os.WriteFile(tmp, []byte(p.Content), 0o644); err != nil {
		_ = os.Remove(tmp)
		return fmt.Sprintf("写入文件失败: %s（提示：当前系统为 Windows，请使用绝对路径如 C:\\Users\\... 的格式）", err.Error()), nil
	}
	if err := os.Rename(tmp, fp); err != nil {
		_ = os.Remove(tmp)
		return fmt.Sprintf("重命名临时文件失败: %s", err.Error()), nil
	}
	return fmt.Sprintf("文件 %s 写入成功（%d 字节）", fp, len(p.Content)), nil
}

// BatchWriteTool creates or replaces all files in one exact batch. Every path
// is validated before the first write so an invalid later entry cannot leave a
// partially applied batch merely because path validation failed.
func BatchWriteTool(ctx context.Context, p BatchWriteParams) (string, error) {
	if len(p.Files) == 0 {
		return "批量写入失败: files 不能为空", nil
	}
	if len(p.Files) > maxBatchWriteFiles {
		return fmt.Sprintf("批量写入失败: 单次最多允许 %d 个文件", maxBatchWriteFiles), nil
	}

	type preparedFile struct {
		path    string
		content string
	}
	prepared := make([]preparedFile, 0, len(p.Files))
	seen := make(map[string]struct{}, len(p.Files))

	for _, file := range p.Files {
		fp, err := safePath(ctx, file.FilePath)
		if err != nil {
			return fmt.Sprintf("批量写入路径校验失败: %s", err.Error()), nil
		}
		key := filepath.Clean(fp)
		if runtime.GOOS == "windows" {
			key = strings.ToLower(key)
		}
		if _, exists := seen[key]; exists {
			return fmt.Sprintf("批量写入失败: 文件路径重复: %s", fp), nil
		}
		seen[key] = struct{}{}
		prepared = append(prepared, preparedFile{path: fp, content: file.Content})
	}

	for _, file := range prepared {
		if err := os.MkdirAll(filepath.Dir(file.path), 0o755); err != nil {
			return fmt.Sprintf("批量写入创建目录失败: %s: %s", filepath.Dir(file.path), err.Error()), nil
		}
		if err := os.WriteFile(file.path+".tmp", []byte(file.content), 0o644); err != nil {
			_ = os.Remove(file.path + ".tmp")
			return fmt.Sprintf("批量写入文件失败: %s: %s", file.path, err.Error()), nil
		}
		if err := os.Rename(file.path+".tmp", file.path); err != nil {
			_ = os.Remove(file.path + ".tmp")
			return fmt.Sprintf("批量写入重命名临时文件失败: %s: %s", file.path, err.Error()), nil
		}
	}

	paths := make([]string, 0, len(prepared))
	for _, file := range prepared {
		paths = append(paths, file.path)
	}
	return fmt.Sprintf("批量写入成功（%d 个文件）: %s", len(prepared), strings.Join(paths, ", ")), nil
}
