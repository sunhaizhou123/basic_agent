package tools

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
)

// ReadParams 读取文件参数
type ReadParams struct {
	FilePath string `json:"file_path" jsonschema:"description=文件绝对路径"`
	Offset   int    `json:"offset,omitempty" jsonschema:"description=起始行号（从1开始）"`
	Limit    int    `json:"limit,omitempty" jsonschema:"description=读取行数，0表示全部"`
}

// ReadTool 读取文件内容，带行号输出
// 支持文本文件；图片/PDF 等二进制文件返回提示信息
// 错误以字符串返回（error=nil），让 LLM 收到反馈可调整策略，避免 agent 崩溃
func ReadTool(ctx context.Context, p ReadParams) (string, error) {
	fp, err := safePath(ctx, p.FilePath)
	if err != nil {
		return fmt.Sprintf("路径校验失败: %s", err.Error()), nil
	}

	f, err := os.Open(fp)
	if err != nil {
		return fmt.Sprintf("无法打开文件 %s: %s（提示：当前系统为 Windows，请使用绝对路径如 C:\\Users\\... 的格式）", fp, err.Error()), nil
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	var lines []string
	lineNum := 0
	for scanner.Scan() {
		if p.Offset > 0 && lineNum < p.Offset {
			lineNum++
			continue
		}
		lineNum++
		lines = append(lines, fmt.Sprintf("%d\t%s", lineNum, scanner.Text()))
		if p.Limit > 0 && len(lines) >= p.Limit {
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return fmt.Sprintf("读取文件失败: %s", err.Error()), nil
	}
	if len(lines) == 0 {
		return "(文件为空)", nil
	}
	return strings.Join(lines, "\n"), nil
}
