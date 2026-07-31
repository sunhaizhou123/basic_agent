package ctxmgr

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// ManagedChatModel is the transparent model-call boundary. Every Generate and
// Stream invocation, including internal ReAct and sub-agent turns, receives a
// fresh context view before the provider is called.
type ManagedChatModel struct {
	inner      model.BaseChatModel
	manager    *Manager
	counter    TokenCounter
	boundTools []*schema.ToolInfo
}

var _ model.ToolCallingChatModel = (*ManagedChatModel)(nil)

func NewManagedChatModel(inner model.BaseChatModel, manager *Manager, counter TokenCounter) (*ManagedChatModel, error) {
	if inner == nil || manager == nil || counter == nil {
		return nil, fmt.Errorf("model, context manager, and token counter are required")
	}
	return &ManagedChatModel{inner: inner, manager: manager, counter: counter}, nil
}

func (m *ManagedChatModel) Generate(ctx context.Context, input []*schema.Message, options ...model.Option) (*schema.Message, error) {
	processed, err := m.process(ctx, input, options...)
	if err != nil {
		return nil, fmt.Errorf("context management before model Generate: %w", err)
	}
	return m.inner.Generate(ctx, processed.Messages, options...)
}

func (m *ManagedChatModel) Stream(ctx context.Context, input []*schema.Message, options ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	processed, err := m.process(ctx, input, options...)
	if err != nil {
		return nil, fmt.Errorf("context management before model Stream: %w", err)
	}
	return m.inner.Stream(ctx, processed.Messages, options...)
}

func (m *ManagedChatModel) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	toolCalling, ok := m.inner.(model.ToolCallingChatModel)
	if !ok {
		return nil, fmt.Errorf("wrapped model does not support immutable tool binding")
	}
	bound, err := toolCalling.WithTools(tools)
	if err != nil {
		return nil, err
	}
	return &ManagedChatModel{
		inner:      bound,
		manager:    m.manager,
		counter:    m.counter,
		boundTools: append([]*schema.ToolInfo(nil), tools...),
	}, nil
}

func (m *ManagedChatModel) process(ctx context.Context, input []*schema.Message, options ...model.Option) (*ContextResult, error) {
	common := model.GetCommonOptions(nil, options...)
	tools := m.boundTools
	if common.Tools != nil {
		tools = common.Tools
	}
	additional, err := countToolDefinitions(m.counter, tools)
	if err != nil {
		return nil, err
	}
	deferred, err := countToolDefinitions(m.counter, common.DeferredTools)
	if err != nil {
		return nil, err
	}
	additional += deferred
	if common.ToolSearchTool != nil {
		search, countErr := countToolDefinitions(m.counter, []*schema.ToolInfo{common.ToolSearchTool})
		if countErr != nil {
			return nil, countErr
		}
		additional += search
	}
	return m.manager.ProcessWithOptions(ctx, input, ProcessOptions{AdditionalTokens: additional})
}

func countToolDefinitions(counter TokenCounter, tools []*schema.ToolInfo) (int, error) {
	total := 0
	for index, tool := range tools {
		if tool == nil {
			return 0, fmt.Errorf("tool definition %d is nil", index)
		}
		// Function/object framing and JSON keys.
		total += 12
		for _, value := range []string{tool.Name, tool.Desc} {
			tokens, err := counter.CountText(value)
			if err != nil {
				return 0, err
			}
			total += tokens
		}
		if tool.ParamsOneOf != nil {
			jsonSchema, err := tool.ParamsOneOf.ToJSONSchema()
			if err != nil {
				return 0, fmt.Errorf("tool %q schema: %w", tool.Name, err)
			}
			encoded, err := json.Marshal(jsonSchema)
			if err != nil {
				return 0, fmt.Errorf("tool %q schema: %w", tool.Name, err)
			}
			tokens, err := counter.CountText(string(encoded))
			if err != nil {
				return 0, err
			}
			total += tokens
		}
	}
	return total, nil
}
