package agent

import (
	"context"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

const (
	// DefaultMaxResultBytes 单个工具结果的最大字节数（30KB）
	DefaultMaxResultBytes = 30000
)

// TrimResult 将工具结果截断到预算范围内
// 保留头尾内容并添加智能截断摘要（UTF-8 安全）
func TrimResult(result string, maxBytes int) string {
	if maxBytes <= 0 {
		maxBytes = DefaultMaxResultBytes
	}
	if len(result) <= maxBytes {
		return result
	}

	// Pre-calculate the separator length using a placeholder
	placeholder := fmt.Sprintf("\n\n... [省略 %d 字节] ...\n\n", 0)
	separatorBudget := len(placeholder)

	half := (maxBytes - separatorBudget) / 2
	if half < 0 {
		half = 0
	}
	// UTF-8 安全：在截断位置向前找到完整的 rune 边界
	head := safeUTF8Cut(result, half)
	tail := safeUTF8CutFromEnd(result, half)

	// 计算省略的中间部分并生成智能摘要
	headEnd := len(head)
	tailStart := len(result) - len(tail)
	omitted := result[headEnd:tailStart]
	notice := "\n\n... (" + analyzeOmittedContent(omitted) + ")\n\n"

	return head + notice + tail
}

// analyzeOmittedContent 分析被省略的中间内容，生成结构化摘要
// 分析是轻量级的（基于字符串前缀匹配），不调用 LLM
func analyzeOmittedContent(omitted string) string {
	lines := strings.Split(omitted, "\n")
	omittedLines := 0
	for _, line := range lines {
		if strings.TrimSpace(line) != "" {
			omittedLines++
		}
	}
	if omittedLines == 0 {
		return fmt.Sprintf("原始大小: %d 字节", len(omitted))
	}

	// 统计代码模式
	funcDefs := 0
	importDecls := 0
	classDecls := 0
	kvPairs := 0
	listItems := 0
	tableRows := 0

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		// 函数定义：Go "func ", Python "def ", JS/TS "function "
		if strings.HasPrefix(trimmed, "func ") || strings.HasPrefix(trimmed, "def ") || strings.HasPrefix(trimmed, "function ") {
			funcDefs++
		}
		// import 声明：Go "import ", Python "import ", JS "import " / "from ... import "
		if strings.HasPrefix(trimmed, "import ") || (strings.HasPrefix(trimmed, "from ") && strings.Contains(trimmed, " import ")) {
			importDecls++
		}
		// 类声明："class " 或 Go "type "
		if strings.HasPrefix(trimmed, "class ") || strings.HasPrefix(trimmed, "type ") {
			classDecls++
		}
		// 键值对："key: value" 或 "key = value"
		if strings.Contains(trimmed, ": ") || strings.Contains(trimmed, " = ") {
			kvPairs++
		}
		// 列表项："- " / "* " / 数字加 ". "
		if strings.HasPrefix(trimmed, "- ") || strings.HasPrefix(trimmed, "* ") ||
			(len(trimmed) > 2 && trimmed[0] >= '0' && trimmed[0] <= '9' && trimmed[1] == '.') {
			listItems++
		}
		// 表格行："| ... |"
		if strings.HasPrefix(trimmed, "|") && strings.HasSuffix(trimmed, "|") {
			tableRows++
		}
	}

	// 优先展示代码结构摘要
	var parts []string
	if funcDefs > 0 {
		parts = append(parts, fmt.Sprintf("%d 个函数定义", funcDefs))
	}
	if importDecls > 0 {
		parts = append(parts, fmt.Sprintf("%d 个 import 声明", importDecls))
	}
	if classDecls > 0 {
		parts = append(parts, fmt.Sprintf("%d 个类声明", classDecls))
	}
	if len(parts) > 0 {
		return fmt.Sprintf("已省略 %d 行，含 %s", omittedLines, strings.Join(parts, "、"))
	}

	// 检测结构化数据模式
	if tableRows > 5 {
		return fmt.Sprintf("已省略 %d 行表格数据", omittedLines)
	}
	if kvPairs > 5 && float64(kvPairs)/float64(omittedLines) > 0.5 {
		return fmt.Sprintf("已省略 %d 行结构化数据", omittedLines)
	}
	if listItems > 5 && float64(listItems)/float64(omittedLines) > 0.5 {
		return fmt.Sprintf("已省略 %d 行列表数据", omittedLines)
	}

	// 回退：行数 + 原始大小
	return fmt.Sprintf("已省略 %d 行，原始大小: %d 字节", omittedLines, len(omitted))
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
	trimmed := TrimResult(result, t.maxBytes)
	if err != nil {
		return trimmed, err
	}
	return trimmed, nil
}
