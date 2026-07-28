package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"basic_agent/internal/auth"
	"basic_agent/internal/modelprovider"

	"github.com/cloudwego/eino/adk"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/schema"
)

func TestSupervisorDelegationUsesUnifiedExecutor(t *testing.T) {
	fake := modelprovider.NewFakeProvider(
		modelprovider.FakeStep{Response: &modelprovider.Response{
			Message: modelprovider.Message{
				Role: modelprovider.RoleAssistant,
				ToolCalls: []modelprovider.ToolCall{{
					ID: "delegate-1", Type: "function", Name: "math_agent",
					Arguments: json.RawMessage(`{"request":"calculate 6*7"}`),
				}},
			},
			StopReason: modelprovider.StopReasonToolCall,
		}},
		modelprovider.FakeStep{Response: &modelprovider.Response{
			Message:    modelprovider.Message{Role: modelprovider.RoleAssistant, Content: "child answer: 42"},
			StopReason: modelprovider.StopReasonEndTurn,
		}},
		modelprovider.FakeStep{Response: &modelprovider.Response{
			Message:    modelprovider.Message{Role: modelprovider.RoleAssistant, Content: "final answer: 42"},
			StopReason: modelprovider.StopReasonEndTurn,
		}},
	)
	chatModel, err := modelprovider.NewEinoChatModelAdapter(fake)
	if err != nil {
		t.Fatal(err)
	}

	registry := NewToolRegistry()
	for _, name := range []string{"calculator", "get_weather", "read"} {
		if err := registry.RegisterWithMeta(newExecutorTestTool(name), ToolMeta{ReadOnly: true}); err != nil {
			t.Fatalf("register %s: %v", name, err)
		}
	}
	audit := &InMemoryAuditSink{}
	executor := NewToolExecutor(registry, WithAuditSink(audit))
	subs := []SubAgentConfig{
		{Name: "math_agent", Description: "math", SystemPrompt: "calculate", Tools: mustExecutorTools(t, executor, "calculator")},
		{Name: "research_agent", Description: "research", SystemPrompt: "research", Tools: mustExecutorTools(t, executor, "get_weather")},
		{Name: "workspace_agent", Description: "workspace", SystemPrompt: "workspace", Tools: mustExecutorTools(t, executor, "read")},
	}
	supervisor, err := NewSupervisorAgent(context.Background(), chatModel, executor, subs, 4)
	if err != nil {
		t.Fatalf("create supervisor: %v", err)
	}
	if _, exists := registry.Get("agent"); exists {
		t.Fatal("legacy fake agent tool must not be registered")
	}
	meta, exists := registry.GetMeta("math_agent")
	if !exists || !meta.Delegation || !meta.ReadOnly {
		t.Fatalf("math_agent delegation metadata = %#v, exists=%v", meta, exists)
	}

	runner := adk.NewRunner(context.Background(), adk.RunnerConfig{Agent: supervisor})
	ctx := auth.WithAuthContext(context.Background(), &auth.AuthContext{
		UserID: "2", UserName: "visitor", Role: auth.RoleVisitor, SessionID: "session-2",
	})
	iterator := runner.Query(ctx, "what is 6*7?")
	final := ""
	for {
		event, ok := iterator.Next()
		if !ok {
			break
		}
		if event.Err != nil {
			t.Fatalf("supervisor run: %v", event.Err)
		}
		if event.Output != nil && event.Output.MessageOutput != nil {
			message := event.Output.MessageOutput.Message
			if message != nil && message.Role == schema.Assistant && len(message.ToolCalls) == 0 {
				final = message.Content
			}
		}
	}
	if final != "final answer: 42" {
		t.Fatalf("final response = %q", final)
	}

	foundDelegationAudit := false
	for _, record := range audit.Records() {
		if record.Tool == "math_agent" && record.Decision == "allow" {
			foundDelegationAudit = true
		}
	}
	if !foundDelegationAudit {
		t.Fatalf("delegation did not pass through executor audit: %#v", audit.Records())
	}

	requests := fake.Requests()
	if len(requests) != 3 {
		t.Fatalf("provider calls = %d, want 3", len(requests))
	}
	foundStructuredResult := false
	for _, message := range requests[2].Messages {
		if message.Role != modelprovider.RoleTool || message.ToolCallID != "delegate-1" {
			continue
		}
		var result ToolResult
		if err := json.Unmarshal([]byte(message.Content), &result); err != nil {
			t.Fatalf("delegation result is not normalized JSON: %v; %q", err, message.Content)
		}
		if result.Metadata.Tool != "math_agent" || result.Metadata.Trusted || !strings.Contains(result.Content, "child answer") {
			t.Fatalf("unexpected delegation result: %#v", result)
		}
		foundStructuredResult = true
	}
	if !foundStructuredResult {
		t.Fatalf("supervisor next turn lacks normalized delegation result: %#v", requests[2].Messages)
	}
}

func TestSupervisorRejectsRawOrRecursiveChildTools(t *testing.T) {
	registry := NewToolRegistry()
	raw := newExecutorTestTool("read")
	if err := registry.RegisterWithMeta(raw, ToolMeta{ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	delegation := newExecutorTestTool("nested_agent")
	if err := registry.RegisterWithMeta(delegation, ToolMeta{ReadOnly: true, Delegation: true}); err != nil {
		t.Fatal(err)
	}
	executor := NewToolExecutor(registry)

	base := []SubAgentConfig{
		{Name: "one", Description: "one", Tools: []tool.BaseTool{raw}},
		{Name: "two", Description: "two", Tools: mustExecutorTools(t, executor, "read")},
	}
	if err := validateSubAgentConfigs(executor, base, nil); err == nil || !strings.Contains(err.Error(), "raw or foreign") {
		t.Fatalf("raw child tool should be rejected, got %v", err)
	}

	base[0].Tools = mustExecutorTools(t, executor, "nested_agent")
	if err := validateSubAgentConfigs(executor, base, nil); err == nil || !strings.Contains(err.Error(), "recursive delegation") {
		t.Fatalf("recursive child tool should be rejected, got %v", err)
	}
}

func mustExecutorTools(t *testing.T, executor *ToolExecutor, names ...string) []tool.BaseTool {
	t.Helper()
	result := make([]tool.BaseTool, 0, len(names))
	for _, name := range names {
		wrapped, ok := executor.Get(name)
		if !ok {
			t.Fatalf("missing executor tool %s", name)
		}
		result = append(result, wrapped)
	}
	return result
}
