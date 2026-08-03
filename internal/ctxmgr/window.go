package ctxmgr

import "github.com/cloudwego/eino/schema"

// TrimByMessageCount keeps system messages and the newest ordinary messages.
func TrimByMessageCount(messages []*schema.Message, maxCount int) []*schema.Message {
	items, _ := prepareContextMessages(messages, 0)
	if maxCount <= 0 {
		result := make([]*schema.Message, 0, len(items))
		for _, item := range items {
			if item.Message.Role == schema.System {
				result = append(result, item.Message)
			}
		}
		return result
	}
	trimmed, _ := trimMessagesByMessageLimit(items, maxCount)
	return flattenContextMessages(trimmed)
}

func trimMessagesByMessageLimit(items []contextMessage, maxMessages int) ([]contextMessage, TrimStats) {
	if maxMessages <= 0 || len(items) == 0 {
		return items, TrimStats{}
	}

	selected := make([]bool, len(items))
	messageCount := 0
	for index, item := range items {
		if isFixedContextMessage(item) {
			selected[index] = true
		}
	}

	latest := latestOrdinaryMessageIndex(items)
	if latest >= 0 {
		selected[latest] = true
		messageCount = 1
	}

	for index := latest - 1; index >= 0; index-- {
		if !isSummaryMessage(items[index].Message) {
			continue
		}
		// Summary represents compressed historical context, not a new message;
		// do not count it against maxMessages so that the full quota is
		// available for ordinary messages.
		selected[index] = true
		break
	}

	for index := latest - 1; index >= 0; index-- {
		if selected[index] || isFixedContextMessage(items[index]) {
			continue
		}
		if messageCount >= maxMessages {
			break
		}
		selected[index] = true
		messageCount++
	}

	ensureAtomicGroups(items, selected)

	result, stats, _ := selectContextMessages(items, selected)
	return result, stats
}
