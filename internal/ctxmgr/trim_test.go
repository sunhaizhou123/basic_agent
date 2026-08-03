package ctxmgr

import (
	"strings"
	"testing"

	"github.com/cloudwego/eino/schema"
)

func assistantToolCall(id, name string) *schema.Message {
	return &schema.Message{
		Role:    schema.Assistant,
		Content: "",
		ToolCalls: []schema.ToolCall{{
			ID:       id,
			Function: schema.FunctionCall{Name: name, Arguments: "{}"},
		}},
	}
}

func toolResult(id string) *schema.Message {
	return &schema.Message{Role: schema.Tool, ToolCallID: id, Content: "ok"}
}

func itemsOf(msgs ...*schema.Message) []contextMessage {
	items := make([]contextMessage, 0, len(msgs))
	for _, m := range msgs {
		items = append(items, contextMessage{Message: m, GroupID: noGroup})
	}
	return items
}

func rolesOf(items []contextMessage) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		parts = append(parts, string(item.Message.Role))
	}
	return strings.Join(parts, ",")
}

func TestNormalizeToolPairing(t *testing.T) {
	tests := []struct {
		name string
		in   []*schema.Message
		want string
	}{
		{
			name: "empty",
			in:   nil,
			want: "",
		},
		{
			name: "orphan tool dropped",
			in: []*schema.Message{
				schema.UserMessage("hi"),
				toolResult("call_1"),
			},
			want: "user",
		},
		{
			name: "valid pair kept",
			in: []*schema.Message{
				schema.UserMessage("hi"),
				assistantToolCall("call_1", "lookup_memory"),
				toolResult("call_1"),
			},
			want: "user,assistant,tool",
		},
		{
			name: "trailing incomplete pair dropped",
			in: []*schema.Message{
				schema.UserMessage("hi"),
				assistantToolCall("call_1", "lookup_memory"),
			},
			want: "user",
		},
		{
			name: "incomplete pair followed by user drops only the group",
			in: []*schema.Message{
				assistantToolCall("call_1", "lookup_memory"),
				schema.UserMessage("next"),
			},
			want: "user",
		},
		{
			name: "mixed valid and broken",
			in: []*schema.Message{
				schema.SystemMessage("sys"),
				schema.UserMessage("hi"),
				assistantToolCall("call_1", "lookup_memory"),
				toolResult("call_1"),
				toolResult("call_orphan"),
				assistantToolCall("call_2", "bash"),
			},
			want: "system,user,assistant,tool",
		},
		{
			name: "system and plain messages preserved",
			in: []*schema.Message{
				schema.SystemMessage("sys"),
				schema.UserMessage("hi"),
				schema.AssistantMessage("hello", nil),
			},
			want: "system,user,assistant",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := rolesOf(normalizeToolPairing(itemsOf(tt.in...)))
			if got != tt.want {
				t.Errorf("normalizeToolPairing roles = %q, want %q", got, tt.want)
			}
		})
	}
}
