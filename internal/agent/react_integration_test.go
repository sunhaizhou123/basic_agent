package agent

import (
	"context"
	"encoding/json"
	"testing"

	"basic_agent/internal/auth"
	"basic_agent/internal/modelprovider"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/schema"
)

func TestReActLoop_AppendsToolResultBeforeNextModelTurn(t *testing.T) {
	fake := modelprovider.NewFakeProvider(
		modelprovider.FakeStep{Response: &modelprovider.Response{
			Message: modelprovider.Message{
				Role: modelprovider.RoleAssistant,
				ToolCalls: []modelprovider.ToolCall{
					{
						ID:        "tool-call-1",
						Type:      "function",
						Name:      "calculator",
						Arguments: json.RawMessage(`{"value":"6*7"}`),
					},
				},
			},
			StopReason: modelprovider.StopReasonToolCall,
		}},
		modelprovider.FakeStep{Response: &modelprovider.Response{
			Message: modelprovider.Message{
				Role:    modelprovider.RoleAssistant,
				Content: "The result is 42.",
			},
			StopReason: modelprovider.StopReasonEndTurn,
		}},
	)
	chatModel, err := modelprovider.NewEinoChatModelAdapter(fake)
	if err != nil {
		t.Fatalf("create Eino adapter: %v", err)
	}

	raw := newExecutorTestTool("calculator")
	raw.run = func(context.Context, string) (string, error) {
		return "42", nil
	}
	registry := NewToolRegistry()
	if err := registry.RegisterWithMeta(raw, ToolMeta{ReadOnly: true}); err != nil {
		t.Fatalf("register calculator: %v", err)
	}
	executor := NewToolExecutor(registry)
	reactAgent, err := NewReActAgent(
		context.Background(),
		"react_test",
		"deterministic test agent",
		"use the calculator when needed",
		chatModel,
		executor.GetBaseTools(),
		4,
	)
	if err != nil {
		t.Fatalf("create ReAct agent: %v", err)
	}
	runner := adk.NewRunner(context.Background(), adk.RunnerConfig{
		Agent: reactAgent,
	})

	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "2", UserName: "visitor", Role: auth.RoleVisitor, SessionID: "session-2",
	})
	iter := runner.Query(ctx, "What is 6*7?")
	var final string
	for {
		event, ok := iter.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			t.Fatalf("agent loop error: %v", event.Err)
		}
		if event.Output == nil || event.Output.MessageOutput == nil {
			continue
		}
		output := event.Output.MessageOutput
		if output.Message != nil &&
			output.Message.Role == schema.Assistant &&
			len(output.Message.ToolCalls) == 0 {
			final = output.Message.Content
		}
	}

	if final != "The result is 42." {
		t.Fatalf("final answer=%q", final)
	}
	if raw.calls.Load() != 1 {
		t.Fatalf("calculator calls=%d, want 1", raw.calls.Load())
	}
	if fake.CallCount() != 2 {
		t.Fatalf("provider calls=%d, want 2", fake.CallCount())
	}

	requests := fake.Requests()
	secondTurn := requests[1].Messages
	var assistantCall *modelprovider.Message
	var toolResult *modelprovider.Message
	for i := range secondTurn {
		message := &secondTurn[i]
		if message.Role == modelprovider.RoleAssistant && len(message.ToolCalls) > 0 {
			assistantCall = message
		}
		if message.Role == modelprovider.RoleTool {
			toolResult = message
		}
	}
	if assistantCall == nil || len(assistantCall.ToolCalls) != 1 {
		t.Fatalf("second provider turn is missing assistant tool call: %#v", secondTurn)
	}
	if toolResult == nil {
		t.Fatalf("second provider turn is missing tool result: %#v", secondTurn)
	}
	if toolResult.ToolCallID != assistantCall.ToolCalls[0].ID ||
		toolResult.ToolCallID != "tool-call-1" {
		t.Fatalf(
			"tool result correlation=%q, assistant call=%q",
			toolResult.ToolCallID,
			assistantCall.ToolCalls[0].ID,
		)
	}
	var normalized ToolResult
	if err := json.Unmarshal([]byte(toolResult.Content), &normalized); err != nil {
		t.Fatalf("tool result is not structured JSON: %v; content=%q", err, toolResult.Content)
	}
	if normalized.Content != "42" || normalized.Error != nil || normalized.Metadata.Trusted {
		t.Fatalf("unexpected normalized tool result: %#v", normalized)
	}
}
