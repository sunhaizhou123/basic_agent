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

type contextMessage struct {
	Message *schema.Message
	Tokens  int
	Pinned  bool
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
		})
	}
	return items, dropped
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
