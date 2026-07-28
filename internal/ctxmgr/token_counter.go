package ctxmgr

import (
	"unicode"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"
)

// TokenCounter Token 计数接口（必交付项）
type TokenCounter interface {
	// CountMessage 估算单条消息的 token 数
	CountMessage(msg *schema.Message) (int, error)
	// CountMessages 估算多条消息的总 token 数
	CountMessages(msgs []*schema.Message) (int, error)
}

// EstimatingTokenCounter 字符估算实现
// 分 CJK 和非 CJK 字符分别估算：
//   - CJK 字符（中日韩）：约 1.5 字符/token（DeepSeek/BPE tokenizer 实测约 1.2~1.8）
//   - 非 CJK 字符（英文/数字/符号）：约 4.0 字符/token（类似 tiktoken cl100k_base 比例）
type EstimatingTokenCounter struct{}

// NewEstimatingTokenCounter 创建字符估算 token 计数器
func NewEstimatingTokenCounter() *EstimatingTokenCounter {
	return &EstimatingTokenCounter{}
}

func (e *EstimatingTokenCounter) CountMessage(msg *schema.Message) (int, error) {
	cjk, nonCJK := countRunes(msg.Content)
	for _, tc := range msg.ToolCalls {
		c, n := countRunes(tc.Function.Name + tc.Function.Arguments)
		cjk += c
		nonCJK += n
	}
	// 多模态消息：图片按 ~256 tokens/张估算，文本部分正常统计
	imageTokens := 0
	for _, part := range msg.UserInputMultiContent {
		if part.Type == schema.ChatMessagePartTypeImageURL {
			imageTokens += 256
		}
		c, n := countRunes(part.Text)
		cjk += c
		nonCJK += n
	}
	if cjk == 0 && nonCJK == 0 && imageTokens == 0 {
		return 0, nil
	}
	// CJK: 1 token ≈ 1.5 字符; 非 CJK: 1 token ≈ 4 字符
	tokens := float64(cjk)/1.5 + float64(nonCJK)/4.0
	return max(1, int(tokens+0.5)) + imageTokens, nil
}

func (e *EstimatingTokenCounter) CountMessages(msgs []*schema.Message) (int, error) {
	total := 0
	for _, m := range msgs {
		n, err := e.CountMessage(m)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}

// countRunes 统计字符串中 CJK 和非 CJK 字符数
func countRunes(s string) (cjk, nonCJK int) {
	for _, r := range s {
		if unicode.Is(unicode.Han, r) ||
			unicode.Is(unicode.Hangul, r) ||
			unicode.Is(unicode.Hiragana, r) ||
			unicode.Is(unicode.Katakana, r) {
			cjk++
		} else if r != utf8.RuneError {
			nonCJK++
		}
	}
	return
}
