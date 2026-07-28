package ctxmgr

import "github.com/cloudwego/eino/schema"

// TrimByMessageCount 保留最近 maxCount 条消息
// system 消息永久保留，tool_call 与 tool 结果配对不拆散
// TrimByMessageCount 保留最近 maxCount 条消息
// system 消息永久保留，tool_call 与 tool 结果配对不拆散
// 无论是否超限，始终调用 ensureToolPairing 清理孤立的 tool 消息
func TrimByMessageCount(messages []*schema.Message, maxCount int) []*schema.Message {
	// 分离 system 消息
	var systemMsgs, otherMsgs []*schema.Message
	for _, m := range messages {
		if m.Role == schema.System {
			systemMsgs = append(systemMsgs, m)
		} else {
			otherMsgs = append(otherMsgs, m)
		}
	}

	// 从尾部取最近的消息（仅超限时裁剪）
	if maxCount <= 0 {
		return append([]*schema.Message(nil), systemMsgs...)
	}

	otherMsgs = ensureToolPairing(otherMsgs)
	if len(otherMsgs) > maxCount {
		groups := groupMessagesForTrim(otherMsgs)
		selected := make([][]*schema.Message, 0, len(groups))
		count := 0
		for i := len(groups) - 1; i >= 0; i-- {
			if count+len(groups[i]) > maxCount {
				break
			}
			count += len(groups[i])
			selected = append([][]*schema.Message{groups[i]}, selected...)
		}
		otherMsgs = flattenMessageGroups(selected)
	}

	// 始终确保 tool_call 和 tool 配对不拆散（即使未超限也可能存在孤立消息）
	otherMsgs = ensureToolPairing(otherMsgs)

	return append(systemMsgs, otherMsgs...)
}

// EnsureToolPairing 确保 tool_call 和 tool 结果配对完整（导出版）
// 在发送消息给 LLM 之前调用，防止 API 因 tool 消息配对不完整而拒绝请求
// groupMessagesForTrim makes an assistant tool-call message and its contiguous
// tool results one atomic trimming unit.
func groupMessagesForTrim(messages []*schema.Message) [][]*schema.Message {
	groups := make([][]*schema.Message, 0, len(messages))
	for i := 0; i < len(messages); {
		current := messages[i]
		group := []*schema.Message{current}
		i++
		if current.Role == schema.Assistant && len(current.ToolCalls) > 0 {
			ids := make(map[string]struct{}, len(current.ToolCalls))
			for _, call := range current.ToolCalls {
				ids[call.ID] = struct{}{}
			}
			for i < len(messages) && messages[i].Role == schema.Tool {
				if _, ok := ids[messages[i].ToolCallID]; !ok {
					break
				}
				group = append(group, messages[i])
				i++
			}
		}
		groups = append(groups, group)
	}
	return groups
}

func flattenMessageGroups(groups [][]*schema.Message) []*schema.Message {
	var messages []*schema.Message
	for _, group := range groups {
		messages = append(messages, group...)
	}
	return messages
}

func EnsureToolPairing(msgs []*schema.Message) []*schema.Message {
	return ensureToolPairing(msgs)
}

// ensureToolPairing 确保 tool_call 和 tool 结果配对完整
// 借鉴 Claude Code 的 adjustIndexToPreserveAPIInvariants 模式：
// 1. 构建 tool result ID 集合，用于检测配对
// 2. 移除没有对应 tool_call 的孤立 tool result
// 3. 移除没有对应 tool result 的未完成 tool_call 消息
// 4. 最终清理：移除开头孤立的 tool result
func ensureToolPairing(msgs []*schema.Message) []*schema.Message {
	if len(msgs) == 0 {
		return msgs
	}

	// 收集所有 tool result 的 ToolCallID（Eino 中 tool 消息的 ToolCallID 对应 tool_call 的 ID）
	toolResultIDs := make(map[string]bool)
	for _, m := range msgs {
		if m.Role == schema.Tool && m.ToolCallID != "" {
			toolResultIDs[m.ToolCallID] = true
		}
	}

	// 收集所有 tool_call 的 ID
	toolCallIDs := make(map[string]bool)
	for _, m := range msgs {
		for _, tc := range m.ToolCalls {
			toolCallIDs[tc.ID] = true
		}
	}

	var filtered []*schema.Message
	for _, m := range msgs {
		// 跳过孤立的 tool result（没有对应的 tool_call 在窗口中）
		if m.Role == schema.Tool && m.ToolCallID != "" {
			if !toolCallIDs[m.ToolCallID] {
				continue
			}
		}

		// 跳过包含未完成 tool_call 的 assistant 消息
		// （有 tool_call 但没有对应的 tool result）
		if len(m.ToolCalls) > 0 {
			allHaveResults := true
			for _, tc := range m.ToolCalls {
				if !toolResultIDs[tc.ID] {
					allHaveResults = false
					break
				}
			}
			if !allHaveResults {
				continue
			}
		}

		filtered = append(filtered, m)
	}

	// 最终清理：移除开头的孤立 tool result（没有前面的 assistant tool_call）
	start := 0
	for start < len(filtered) && filtered[start].Role == schema.Tool {
		start++
	}

	return filtered[start:]
}
