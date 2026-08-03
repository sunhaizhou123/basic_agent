package ctxmgr

import (
	"errors"
	"fmt"

	"github.com/cloudwego/eino/schema"
)

type TrimStats struct {
	RemovedMessages int
	RemovedTokens   int
}

const noGroup = -1

type contextMessage struct {
	Message *schema.Message
	Tokens  int
	Pinned  bool
	GroupID int
}

func prepareContextMessages(messages []*schema.Message, pinnedPrefixMessages int) ([]contextMessage, int) {
	items := make([]contextMessage, 0, len(messages))
	dropped := 0
	for index, message := range messages {
		if message == nil || !validMessageRole(message.Role) {
			dropped++
			continue
		}
		items = append(items, contextMessage{
			Message: cloneMessage(message),
			Pinned:  index < pinnedPrefixMessages,
			GroupID: noGroup,
		})
	}
	normalized := normalizeToolPairing(items)
	dropped += len(items) - len(normalized)
	items = normalized
	buildAtomicGroups(items)
	return items, dropped
}

// normalizeToolPairing drops messages that break the assistant-tool_call /
// tool-result pairing required by OpenAI-compatible providers: a role=tool
// message without a preceding assistant tool_call, and an assistant tool_call
// that never receives its tool results. Older checkpoints may contain orphaned
// tool messages (produced when streaming assistant tool_calls were not
// persisted), which otherwise make the model reject the whole request with a
// 400. Messages outside a tool-call group pass through unchanged.
func normalizeToolPairing(items []contextMessage) []contextMessage {
	out := make([]contextMessage, 0, len(items))
	type openGroup struct {
		assistantIdx int
		callIDs      map[string]struct{}
	}
	var open *openGroup
	// closeOpen 关闭当前 tool_call 窗口。若仍有未收到的工具结果，视为
	// 不完整组整体丢弃（连同其后已消费的工具结果）。
	closeOpen := func() {
		if open != nil && len(open.callIDs) > 0 {
			out = out[:open.assistantIdx]
		}
		open = nil
	}
	for _, item := range items {
		msg := item.Message
		switch msg.Role {
		case schema.Assistant:
			closeOpen()
			if len(msg.ToolCalls) > 0 {
				open = &openGroup{
					assistantIdx: len(out),
					callIDs:      make(map[string]struct{}, len(msg.ToolCalls)),
				}
				for _, tc := range msg.ToolCalls {
					if tc.ID != "" {
						open.callIDs[tc.ID] = struct{}{}
					}
				}
			}
			out = append(out, item)
		case schema.Tool:
			if open != nil {
				if _, ok := open.callIDs[msg.ToolCallID]; ok {
					delete(open.callIDs, msg.ToolCallID)
					out = append(out, item)
					continue
				}
			}
			// 无前置 assistant tool_call 的孤立工具结果：丢弃
		default:
			closeOpen()
			out = append(out, item)
		}
	}
	closeOpen()
	return out
}

func validMessageRole(role schema.RoleType) bool {
	switch role {
	case schema.System, schema.User, schema.Assistant, schema.Tool:
		return true
	default:
		return false
	}
}

func countContextMessageTokens(items []contextMessage, counter TokenCounter) error {
	for index := range items {
		tokens, err := counter.CountMessage(items[index].Message)
		if err != nil {
			return fmt.Errorf("count message %d: %w", index, err)
		}
		items[index].Tokens = tokens
	}
	return nil
}

func flattenContextMessages(items []contextMessage) []*schema.Message {
	messages := make([]*schema.Message, 0, len(items))
	for _, item := range items {
		messages = append(messages, item.Message)
	}
	return messages
}

func isFixedContextMessage(item contextMessage) bool {
	return item.Pinned || item.Message.Role == schema.System
}

// TrimByTokenCount is the compatibility hard-trim entry point. It trims
// individual messages and keeps system messages.
func TrimByTokenCount(messages []*schema.Message, maxTokens int, counter TokenCounter) ([]*schema.Message, error) {
	if counter == nil {
		return nil, errors.New("token counter is required")
	}
	if maxTokens < 0 {
		return nil, ErrInvalidTokenBudget
	}
	items, _ := prepareContextMessages(messages, 0)
	if err := countContextMessageTokens(items, counter); err != nil {
		return nil, err
	}
	trimmed, _, err := trimMessagesByTokenLimit(items, maxTokens)
	if err != nil {
		return nil, err
	}
	return flattenContextMessages(trimmed), nil
}

func trimMessagesByTokenLimit(items []contextMessage, maxTokens int) ([]contextMessage, TrimStats, error) {
	if maxTokens < 0 {
		return nil, TrimStats{}, ErrInvalidTokenBudget
	}
	if len(items) == 0 {
		return items, TrimStats{}, nil
	}

	selected := make([]bool, len(items))
	fixedTokens := 0
	for index, item := range items {
		if isFixedContextMessage(item) {
			selected[index] = true
			fixedTokens += item.Tokens
		}
	}
	if fixedTokens > maxTokens {
		return nil, TrimStats{}, fmt.Errorf("%w: fixed=%d budget=%d", ErrFixedContextOverBudget, fixedTokens, maxTokens)
	}

	latest := latestOrdinaryMessageIndex(items)
	used := fixedTokens
	if latest >= 0 {
		if used+items[latest].Tokens > maxTokens {
			return nil, TrimStats{}, fmt.Errorf("%w: latest=%d fixed=%d budget=%d", ErrLatestMessageOverBudget, items[latest].Tokens, fixedTokens, maxTokens)
		}
		selected[latest] = true
		used += items[latest].Tokens
	}

	for index := latest - 1; index >= 0; index-- {
		if !isSummaryMessage(items[index].Message) {
			continue
		}
		if used+items[index].Tokens <= maxTokens {
			selected[index] = true
			used += items[index].Tokens
		}
		break
	}
	for index := latest - 1; index >= 0; index-- {
		if selected[index] || isFixedContextMessage(items[index]) {
			continue
		}
		if used+items[index].Tokens > maxTokens {
			break
		}
		selected[index] = true
		used += items[index].Tokens
	}

	ensureAtomicGroups(items, selected)

	return selectContextMessages(items, selected)
}

func latestOrdinaryMessageIndex(items []contextMessage) int {
	for index := len(items) - 1; index >= 0; index-- {
		if !isFixedContextMessage(items[index]) {
			return index
		}
	}
	return -1
}

func selectContextMessages(items []contextMessage, selected []bool) ([]contextMessage, TrimStats, error) {
	result := make([]contextMessage, 0, len(items))
	stats := TrimStats{}
	for index, item := range items {
		if selected[index] {
			result = append(result, item)
			continue
		}
		stats.RemovedMessages++
		stats.RemovedTokens += item.Tokens
	}
	return result, stats, nil
}

// buildAtomicGroups scans the items slice and assigns the same GroupID to
// each Assistant+ToolCalls message and its corresponding Tool Result messages.
// Messages not in any group retain GroupID = noGroup.
func buildAtomicGroups(items []contextMessage) {
	groupID := 0
	for i := range items {
		msg := items[i].Message
		if msg.Role != schema.Assistant || len(msg.ToolCalls) == 0 {
			continue
		}
		// Collect all ToolCall IDs from this Assistant message.
		callIDs := make(map[string]struct{}, len(msg.ToolCalls))
		for _, tc := range msg.ToolCalls {
			if tc.ID != "" {
				callIDs[tc.ID] = struct{}{}
			}
		}
		if len(callIDs) == 0 {
			continue
		}
		// Assign the Assistant message to the group.
		items[i].GroupID = groupID
		// Scan forward to find matching Tool Result messages.
		for j := i + 1; j < len(items); j++ {
			if items[j].Message.Role != schema.Tool {
				break
			}
			if _, ok := callIDs[items[j].Message.ToolCallID]; !ok {
				break
			}
			items[j].GroupID = groupID
		}
		groupID++
	}
}

// groupMembersMap builds a mapping from GroupID to the slice of item indexes
// belonging to that group. Only groups with GroupID >= 0 are included.
func groupMembersMap(items []contextMessage) map[int][]int {
	m := make(map[int][]int)
	for i, item := range items {
		if item.GroupID != noGroup {
			m[item.GroupID] = append(m[item.GroupID], i)
		}
	}
	return m
}

// ensureAtomicGroups corrects a selected boolean slice so that no atomic group
// is partially selected. If a group has some members selected and some not:
//   - If any member is a fixed context message, select all members (fixed
//     messages must not be dropped).
//   - Otherwise, deselect all members (the whole group is trimmed together).
func ensureAtomicGroups(items []contextMessage, selected []bool) {
	groups := groupMembersMap(items)
	for _, members := range groups {
		hasSelected := false
		hasUnselected := false
		hasFixed := false
		for _, idx := range members {
			if selected[idx] {
				hasSelected = true
			} else {
				hasUnselected = true
			}
			if isFixedContextMessage(items[idx]) {
				hasFixed = true
			}
		}
		if !hasSelected || !hasUnselected {
			continue
		}
		// Partially selected group.
		if hasFixed {
			// Fixed messages must stay; select all members.
			for _, idx := range members {
				selected[idx] = true
			}
		} else {
			// No fixed messages; deselect all members.
			for _, idx := range members {
				selected[idx] = false
			}
		}
	}
}
