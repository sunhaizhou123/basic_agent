package ctxmgr

import (
	"math"

	"github.com/cloudwego/eino/schema"
)

const (
	summaryStateContentKey = "context_manager.summary_content"
	summaryStateCoveredKey = "context_manager.summary_covered_messages"
)

type RollingSummaryState struct {
	Message         *schema.Message
	CoveredMessages int
}

// LoadRollingSummaryState reads request-view metadata from Checkpoint.State.
// Invalid or stale values fail closed to an empty state.
func LoadRollingSummaryState(state map[string]any, historyMessages int) RollingSummaryState {
	if historyMessages < 0 || state == nil {
		return RollingSummaryState{}
	}
	content, _ := state[summaryStateContentKey].(string)
	covered, ok := stateInt(state[summaryStateCoveredKey])
	if !ok || covered < 0 || covered > historyMessages || content == "" {
		return RollingSummaryState{}
	}
	return RollingSummaryState{Message: SummaryMessage(content), CoveredMessages: covered}
}

// StoreRollingSummaryState updates summary metadata without changing the
// checkpoint's original Messages collection.
func StoreRollingSummaryState(state map[string]any, current RollingSummaryState, update *SummaryUpdate, historyMessages int) RollingSummaryState {
	if state == nil || update == nil || update.Message == nil || update.CoveredMessages <= 0 {
		return current
	}
	covered := current.CoveredMessages + update.CoveredMessages
	if covered > historyMessages {
		covered = historyMessages
	}
	state[summaryStateContentKey] = update.Message.Content
	state[summaryStateCoveredKey] = covered
	return RollingSummaryState{Message: SummaryMessage(update.Message.Content), CoveredMessages: covered}
}

// SummaryMessage restores a persisted untrusted rolling-summary record.
func SummaryMessage(content string) *schema.Message {
	message := schema.UserMessage(content)
	if len(content) < len(summaryMarkerPrefix) || content[:len(summaryMarkerPrefix)] != summaryMarkerPrefix {
		message = newSummaryMessage(content)
	} else {
		message.Extra = map[string]any{summaryExtraKey: true}
	}
	return message
}

func stateInt(value any) (int, bool) {
	switch typed := value.(type) {
	case int:
		return typed, true
	case int64:
		converted := int(typed)
		if int64(converted) != typed {
			return 0, false
		}
		return converted, true
	case float64:
		converted := int(typed)
		if typed != math.Trunc(typed) || float64(converted) != typed {
			return 0, false
		}
		return converted, true
	default:
		return 0, false
	}
}
