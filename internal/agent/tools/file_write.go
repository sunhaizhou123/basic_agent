package tools

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
)

// WriteParams 写入文件参数
type WriteParams struct {
	FilePath string `json:"file_path" jsonschema:"description=文件路径"`
	Content  string `json:"content" jsonschema:"description=写入内容"`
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

	if err := os.WriteFile(fp, []byte(p.Content), 0o644); err != nil {
		return fmt.Sprintf("写入文件失败: %s（提示：当前系统为 Windows，请使用绝对路径如 C:\\Users\\... 的格式）", err.Error()), nil
	}
	return fmt.Sprintf("文件 %s 写入成功（%d 字节）", fp, len(p.Content)), nil
}
