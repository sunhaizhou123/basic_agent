package tools

import (
	"context"
	"fmt"
	"os"
	"strings"
)

// EditParams 文件编辑参数（精确字符串替换）
type EditParams struct {
	FilePath  string `json:"file_path" jsonschema:"description=文件路径"`
	OldString string `json:"old_string" jsonschema:"description=要替换的原始文本"`
	NewString string `json:"new_string" jsonschema:"description=替换后的文本"`
}

// EditTool 在文件中执行精确字符串替换（HITL Recommended）
// old_string 必须在文件中唯一匹配，否则报错
// 错误以字符串返回（error=nil），让 LLM 收到反馈可调整策略，避免 agent 崩溃
func EditTool(ctx context.Context, p EditParams) (string, error) {
	fp, err := safePath(ctx, p.FilePath)
	if err != nil {
		return fmt.Sprintf("路径校验失败: %s", err.Error()), nil
	}
	data, err := os.ReadFile(fp)
	if err != nil {
		return fmt.Sprintf("无法读取文件 %s: %s（提示：当前系统为 Windows，请使用绝对路径如 C:\\Users\\... 的格式）", fp, err.Error()), nil
	}

	content := string(data)
	count := strings.Count(content, p.OldString)
	if count == 0 {
		return "未找到要替换的文本", nil
	}
	if count > 1 {
		return fmt.Sprintf("找到 %d 处匹配，要求唯一匹配才能替换", count), nil
	}

	newContent := strings.Replace(content, p.OldString, p.NewString, 1)
	// Write to temp file first, then rename for atomic replacement to avoid
	// corruption on crash.
	tmp := fp + ".tmp"
	if err := os.WriteFile(tmp, []byte(newContent), 0o644); err != nil {
		_ = os.Remove(tmp)
		return fmt.Sprintf("写入文件失败: %s", err.Error()), nil
	}
	if err := os.Rename(tmp, fp); err != nil {
		_ = os.Remove(tmp)
		return fmt.Sprintf("重命名临时文件失败: %s", err.Error()), nil
	}
	return fmt.Sprintf("文件 %s 替换成功（1 处）", fp), nil
}
