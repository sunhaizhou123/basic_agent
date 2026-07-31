package ctxmgr

import (
	"errors"
	"unicode"
	"unicode/utf8"

	"github.com/cloudwego/eino/schema"
)

// TokenCounter Token 计数接口（必交付项）
type TokenCounter interface {
	// CountText counts arbitrary text without chat-protocol overhead.
	CountText(text string) (int, error)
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

func (e *EstimatingTokenCounter) CountText(text string) (int, error) {
	cjk, nonCJK := countRunes(text)
	if cjk == 0 && nonCJK == 0 {
		return 0, nil
	}
	tokens := float64(cjk)/1.5 + float64(nonCJK)/4.0
	return max(1, int(tokens+0.5)), nil
}

func (e *EstimatingTokenCounter) CountMessage(msg *schema.Message) (int, error) {
	if msg == nil {
		return 0, errors.New("message is nil")
	}
	// Four tokens conservatively approximate the provider's per-message role
	// and framing markers. Count every protocol field that is sent on the wire.
	total := 4
	for _, value := range []string{
		string(msg.Role), msg.Content, msg.Name, msg.ToolCallID, msg.ToolName,
		msg.ReasoningContent,
	} {
		n, err := e.CountText(value)
		if err != nil {
			return 0, err
		}
		total += n
	}
	for _, tc := range msg.ToolCalls {
		// Include ID/type/framing as well as function name and arguments.
		total += 4
		for _, value := range []string{tc.ID, tc.Type, tc.Function.Name, tc.Function.Arguments} {
			n, err := e.CountText(value)
			if err != nil {
				return 0, err
			}
			total += n
		}
	}
	// 多模态消息：图片按 ~256 tokens/张估算，文本部分正常统计
	imageTokens := 0
	for _, part := range msg.MultiContent {
		if part.Type == schema.ChatMessagePartTypeImageURL {
			imageTokens += 256
		}
		n, err := e.CountText(part.Text)
		if err != nil {
			return 0, err
		}
		total += n
	}
	for _, part := range msg.UserInputMultiContent {
		if part.Type == schema.ChatMessagePartTypeImageURL {
			imageTokens += 256
		}
		n, err := e.CountText(part.Text)
		if err != nil {
			return 0, err
		}
		total += n
	}
	for _, part := range msg.AssistantGenMultiContent {
		if part.Type == schema.ChatMessagePartTypeImageURL {
			imageTokens += 256
		}
		n, err := e.CountText(part.Text)
		if err != nil {
			return 0, err
		}
		total += n
		if part.Reasoning != nil {
			n, err = e.CountText(part.Reasoning.Text + part.Reasoning.Signature)
			if err != nil {
				return 0, err
			}
			total += n
		}
	}
	return total + imageTokens, nil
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
