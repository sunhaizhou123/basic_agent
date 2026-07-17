package ctxmgr

import "github.com/cloudwego/eino/schema"

// TrimByTokenCount 保留最近 maxTokens 个 token
// system 消息永久保留，tool_call 与 tool 结果配对不拆散
func TrimByTokenCount(messages []*schema.Message, maxTokens int, counter TokenCounter) ([]*schema.Message, error) {
	total, err := counter.CountMessages(messages)
	if err != nil {
		return nil, err
	}
	if total <= maxTokens {
		return messages, nil
	}

	// 分离 system 消息
	var systemMsgs, otherMsgs []*schema.Message
	for _, m := range messages {
		if m.Role == schema.System {
			systemMsgs = append(systemMsgs, m)
		} else {
			otherMsgs = append(otherMsgs, m)
		}
	}

	if len(otherMsgs) == 0 {
		return messages, nil
	}

	// 从尾部逐步加入消息直到达到 token 限制
	var selected []*schema.Message
	tokenCount := 0
	for i := len(otherMsgs) - 1; i >= 0; i-- {
		n, err := counter.CountMessage(otherMsgs[i])
		if err != nil {
			return nil, err
		}
		if tokenCount+n > maxTokens {
			break
		}
		tokenCount += n
		selected = append([]*schema.Message{otherMsgs[i]}, selected...)
	}

	selected = ensureToolPairing(selected)
	return append(systemMsgs, selected...), nil
}
