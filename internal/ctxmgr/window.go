package ctxmgr

import "github.com/cloudwego/eino/schema"

// TrimByMessageCount 保留最近 maxCount 条消息
// system 消息永久保留，tool_call 与 tool 结果配对不拆散
func TrimByMessageCount(messages []*schema.Message, maxCount int) []*schema.Message {
	if len(messages) <= maxCount {
		return messages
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

	// 从尾部取最近的消息
	if len(otherMsgs) > maxCount {
		otherMsgs = otherMsgs[len(otherMsgs)-maxCount:]
	}

	// 确保 tool_call 和 tool 配对不拆散
	otherMsgs = ensureToolPairing(otherMsgs)

	return append(systemMsgs, otherMsgs...)
}

// ensureToolPairing 确保 tool_call 和 tool 结果不拆散
func ensureToolPairing(msgs []*schema.Message) []*schema.Message {
	if len(msgs) == 0 {
		return msgs
	}

	// 移除开头孤立的 tool 结果（没有配对的 tool_call）
	start := 0
	for start < len(msgs) && msgs[start].Role == schema.Tool {
		start++
	}
	msgs = msgs[start:]

	// 移除末尾没有配对 tool 结果的 tool_call 消息
	for len(msgs) > 0 && len(msgs[len(msgs)-1].ToolCalls) > 0 {
		msgs = msgs[:len(msgs)-1]
	}

	return msgs
}
