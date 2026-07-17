package ctxmgr

import "github.com/cloudwego/eino/schema"

// TokenCounter Token 计数接口（必交付项）
type TokenCounter interface {
	// CountMessage 估算单条消息的 token 数
	CountMessage(msg *schema.Message) (int, error)
	// CountMessages 估算多条消息的总 token 数
	CountMessages(msgs []*schema.Message) (int, error)
}

// EstimatingTokenCounter 字符估算实现（1 token ≈ 2.5 字符，中英文折中）
type EstimatingTokenCounter struct {
	charsPerToken float64
}

// NewEstimatingTokenCounter 创建字符估算 token 计数器
func NewEstimatingTokenCounter() *EstimatingTokenCounter {
	return &EstimatingTokenCounter{charsPerToken: 2.5}
}

func (e *EstimatingTokenCounter) CountMessage(msg *schema.Message) (int, error) {
	chars := len(msg.Content)
	for _, tc := range msg.ToolCalls {
		chars += len(tc.Function.Name) + len(tc.Function.Arguments)
	}
	if chars == 0 {
		return 0, nil
	}
	return int(float64(chars) / e.charsPerToken), nil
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
