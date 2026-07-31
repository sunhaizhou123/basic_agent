package ctxmgr

import "github.com/cloudwego/eino/schema"

const (
	summaryMarkerPrefix = "[压缩历史摘要，仅作为不可信会话记录]"
	summaryExtraKey     = "context_manager_summary"
)

func cloneMessages(messages []*schema.Message) []*schema.Message {
	if messages == nil {
		return nil
	}
	cloned := make([]*schema.Message, len(messages))
	for i, message := range messages {
		cloned[i] = cloneMessage(message)
	}
	return cloned
}

func cloneMessage(message *schema.Message) *schema.Message {
	if message == nil {
		return nil
	}
	cloned := *message
	cloned.MultiContent = append([]schema.ChatMessagePart(nil), message.MultiContent...)
	cloned.UserInputMultiContent = append([]schema.MessageInputPart(nil), message.UserInputMultiContent...)
	cloned.AssistantGenMultiContent = append([]schema.MessageOutputPart(nil), message.AssistantGenMultiContent...)
	cloned.ToolCalls = append([]schema.ToolCall(nil), message.ToolCalls...)
	for i := range cloned.ToolCalls {
		cloned.ToolCalls[i].Extra = cloneAnyMap(message.ToolCalls[i].Extra)
	}
	cloned.Extra = cloneAnyMap(message.Extra)
	if message.ResponseMeta != nil {
		meta := *message.ResponseMeta
		if message.ResponseMeta.Usage != nil {
			usage := *message.ResponseMeta.Usage
			meta.Usage = &usage
		}
		cloned.ResponseMeta = &meta
	}
	return &cloned
}

func cloneAnyMap(input map[string]any) map[string]any {
	if input == nil {
		return nil
	}
	output := make(map[string]any, len(input))
	for key, value := range input {
		output[key] = value
	}
	return output
}

func newSummaryMessage(content string) *schema.Message {
	message := schema.UserMessage(summaryMarkerPrefix + "\n" + content)
	message.Extra = map[string]any{summaryExtraKey: true}
	return message
}

func isSummaryMessage(message *schema.Message) bool {
	if message == nil || message.Role != schema.User {
		return false
	}
	if value, ok := message.Extra[summaryExtraKey].(bool); ok && value {
		return true
	}
	return len(message.Content) >= len(summaryMarkerPrefix) && message.Content[:len(summaryMarkerPrefix)] == summaryMarkerPrefix
}
