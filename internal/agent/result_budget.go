package agent

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const (
	// DefaultMaxResultBytes 单个工具结果的最大字节数（30KB）
	DefaultMaxResultBytes = 30000
	// TruncationNotice 截断提示
	TruncationNotice = "\n\n... (结果已截断，原始大小: %d 字节)"
)

// TrimResult 将工具结果截断到预算范围内
// 保留头尾内容并添加截断提示（UTF-8 安全）
func TrimResult(result string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxResultBytes
	}
	if len(result) <= maxBytes {
		return result
	}

	half := maxBytes / 2
	// UTF-8 安全：在截断位置向前找到完整的 rune 边界
	head := safeUTF8Cut(result, half)
	tail := safeUTF8CutFromEnd(result, half)
	notice := fmt.Sprintf(TruncationNotice, len(result))
	return head + notice + tail
}

// safeUTF8Cut 从开头截取不超过 maxLen 字节的完整 UTF-8 字符串
func safeUTF8Cut(s string, maxLen int) string {
	if maxLen >= len(s) {
		return s
	}
	// 向前找到完整的 rune 边界
	for maxLen > 0 && !isRuneStart(s[maxLen]) {
		maxLen--
	}
	return s[:maxLen]
}

// safeUTF8CutFromEnd 从末尾截取不超过 maxLen 字节的完整 UTF-8 字符串
func safeUTF8CutFromEnd(s string, maxLen int) string {
	start := len(s) - maxLen
	if start <= 0 {
		return s
	}
	// 向后找到完整的 rune 边界
	for start < len(s) && !isRuneStart(s[start]) {
		start++
	}
	return s[start:]
}

// isRuneStart 检查字节是否为 UTF-8 rune 的起始字节
func isRuneStart(b byte) bool {
	// UTF-8 起始字节：0xxxxxxx (ASCII) 或 11xxxxxx
	// 后续字节：10xxxxxx
	return b&0xC0 != 0x80
}

// budgetTool 包装工具，截断过大的工具结果以保护上下文窗口
type budgetTool struct {
	inner    tool.InvokableTool
	maxBytes int
}

// Info 返回工具元信息（直接透传）
func (t *budgetTool) Info(ctx context.Context) (*schema.ToolInfo, error) {
	return t.inner.Info(ctx)
}

// InvokableRun 执行工具并截断结果
func (t *budgetTool) InvokableRun(ctx context.Context, argumentsInJSON string, opts ...tool.Option) (string, error) {
	result, err := t.inner.InvokableRun(ctx, argumentsInJSON, opts...)
	if err != nil {
		return result, err
	}
	return TrimResult(result, t.maxBytes), nil
}
