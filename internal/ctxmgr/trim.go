package ctxmgr

import (
	"errors"
	"fmt"

	"github.com/cloudwego/eino/schema"
)

var (
	ErrInvalidTokenBudget     = errors.New("token budget must not be negative")
	ErrFixedContextOverBudget = errors.New("fixed system context exceeds token budget")
)

// TrimByTokenCount 保留最近 maxTokens 个 token
// system 消息永久保留，tool_call 与 tool 结果配对不拆散
// 无论是否超限，始终调用 ensureToolPairing 清理孤立的 tool 消息
func TrimByTokenCount(messages []*schema.Message, maxTokens int, counter TokenCounter) ([]*schema.Message, error) {
	if counter == nil {
		return nil, errors.New("token counter is required")
	}
	if maxTokens < 0 {
		return nil, ErrInvalidTokenBudget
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

	systemTokens, err := counter.CountMessages(systemMsgs)
	if err != nil {
		return nil, err
	}
	if systemTokens > maxTokens {
		return nil, fmt.Errorf("%w: fixed=%d budget=%d", ErrFixedContextOverBudget, systemTokens, maxTokens)
	}
	available := maxTokens - systemTokens

	// 仅超限时才裁剪
	otherMsgs = ensureToolPairing(otherMsgs)
	otherTokens, err := counter.CountMessages(otherMsgs)
	if err != nil {
		return nil, err
	}
	if otherTokens > available {
		// 从尾部逐步加入消息直到达到 token 限制
		groups := groupMessagesForTrim(otherMsgs)
		selected := make([][]*schema.Message, 0, len(groups))
		tokenCount := 0
		for i := len(groups) - 1; i >= 0; i-- {
			n, err := counter.CountMessages(groups[i])
			if err != nil {
				return nil, err
			}
			if tokenCount+n > available {
				break
			}
			tokenCount += n
			selected = append([][]*schema.Message{groups[i]}, selected...)
		}
		otherMsgs = flattenMessageGroups(selected)
	}

	// 始终确保 tool_call 和 tool 配对不拆散（即使未超限也可能存在孤立消息）
	otherMsgs = ensureToolPairing(otherMsgs)

	return append(systemMsgs, otherMsgs...), nil
}
