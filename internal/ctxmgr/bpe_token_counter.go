package ctxmgr

import (
	"errors"
	"os"

	"basic_agent/internal/logger"

	"github.com/cloudwego/eino/schema"
)

// BpeTokenCounter 基于 BPE 分词器的 TokenCounter 实现
// 从 HuggingFace tokenizer.json 文件加载词表和合并规则，进行精确 token 计数
// 如果加载失败，自动降级到 EstimatingTokenCounter
type BpeTokenCounter struct {
	tokenizer *BpeTokenizer
	fallback  *EstimatingTokenCounter // 降级备用
}

// NewBpeTokenCounter 从指定路径加载 tokenizer.json 创建 BPE token 计数器
// 如果文件不存在或加载失败，降级到字符估算计数器并记录警告
func NewBpeTokenCounter(tokenizerPath string) *BpeTokenCounter {
	counter := &BpeTokenCounter{
		fallback: NewEstimatingTokenCounter(),
	}

	if tokenizerPath == "" {
		logger.Infof("token 计数将使用字符估算模式（TOKENIZER_PATH 未设置）")
		return counter
	}

	if _, err := os.Stat(tokenizerPath); os.IsNotExist(err) {
		logger.Infof("token 计数将使用字符估算模式（tokenizer 文件不存在: %s）", tokenizerPath)
		return counter
	}

	tok, err := LoadBpeTokenizer(tokenizerPath)
	if err != nil {
		logger.Warnf("加载 tokenizer 失败 (%v)，token 计数将使用字符估算模式", err)
		return counter
	}

	counter.tokenizer = tok
	logger.Debugf("token 计数将使用精确分词模式 (%s)", tokenizerPath)
	return counter
}

// IsBpeLoaded 返回是否成功加载了 BPE 分词器
func (c *BpeTokenCounter) IsBpeLoaded() bool {
	return c.tokenizer != nil
}

// CountText counts arbitrary text without message framing overhead.
// When BPE tokenizer returns 0 for non-empty text (e.g. custom/mismatched vocabulary),
// falls back to EstimatingTokenCounter for a reasonable approximation rather than
// treating non-empty text as zero tokens.
func (c *BpeTokenCounter) CountText(text string) (int, error) {
	if c.tokenizer == nil {
		return c.fallback.CountText(text)
	}
	count := c.tokenizer.CountTokens(text)
	if count == 0 && text != "" {
		// A custom/mismatched vocabulary may not contain every byte-level token.
		// Never treat non-empty wire text as free.
		return c.fallback.CountText(text)
	}
	return count, nil
}

// CountMessage 估算单条消息的 token 数
func (c *BpeTokenCounter) CountMessage(msg *schema.Message) (int, error) {
	if c.tokenizer == nil {
		return c.fallback.CountMessage(msg)
	}
	if msg == nil {
		return 0, errors.New("message is nil")
	}

	total := 4

	for _, value := range []string{
		string(msg.Role), msg.Content, msg.Name, msg.ToolCallID, msg.ToolName,
		msg.ReasoningContent,
	} {
		tokens, err := c.CountText(value)
		if err != nil {
			return 0, err
		}
		total += tokens
	}

	// 计算 Tool Calls
	for _, tc := range msg.ToolCalls {
		total += 4
		for _, value := range []string{tc.ID, tc.Type, tc.Function.Name, tc.Function.Arguments} {
			tokens, err := c.CountText(value)
			if err != nil {
				return 0, err
			}
			total += tokens
		}
	}

	// 多模态消息
	for _, part := range msg.MultiContent {
		if part.Type == schema.ChatMessagePartTypeImageURL {
			total += 256
		}
		tokens, err := c.CountText(part.Text)
		if err != nil {
			return 0, err
		}
		total += tokens
	}
	for _, part := range msg.UserInputMultiContent {
		if part.Type == schema.ChatMessagePartTypeImageURL {
			// 图片按 ~256 tokens/张估算（BPE 无法精确计算图片 token）
			total += 256
		}
		tokens, err := c.CountText(part.Text)
		if err != nil {
			return 0, err
		}
		total += tokens
	}
	for _, part := range msg.AssistantGenMultiContent {
		if part.Type == schema.ChatMessagePartTypeImageURL {
			total += 256
		}
		tokens, err := c.CountText(part.Text)
		if err != nil {
			return 0, err
		}
		total += tokens
		if part.Reasoning != nil {
			for _, value := range []string{part.Reasoning.Text, part.Reasoning.Signature} {
				tokens, err := c.CountText(value)
				if err != nil {
					return 0, err
				}
				total += tokens
			}
		}
	}

	return total, nil
}

// CountMessages 估算多条消息的总 token 数
func (c *BpeTokenCounter) CountMessages(msgs []*schema.Message) (int, error) {
	total := 0
	for _, m := range msgs {
		n, err := c.CountMessage(m)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return total, nil
}
