package modelprovider

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

type recordingEinoModel struct {
	input   []*schema.Message
	options *model.Options
	output  *schema.Message
	err     error
}

func (m *recordingEinoModel) Generate(
	_ context.Context,
	input []*schema.Message,
	opts ...model.Option,
) (*schema.Message, error) {
	m.input = input
	m.options = model.GetCommonOptions(nil, opts...)
	return m.output, m.err
}

func (m *recordingEinoModel) Stream(
	ctx context.Context,
	input []*schema.Message,
	opts ...model.Option,
) (*schema.StreamReader[*schema.Message], error) {
	output, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	if output == nil {
		reader, writer := schema.Pipe[*schema.Message](0)
		writer.Send(nil, io.ErrUnexpectedEOF)
		writer.Close()
		return reader, nil
	}
	return schema.StreamReaderFromArray([]*schema.Message{output}), nil
}

func TestFakeProviderCapturesEinoRequest(t *testing.T) {
	fake := NewFakeProvider(FakeStep{
		Response: &Response{
			Message:    Message{Role: RoleAssistant, Content: "captured"},
			StopReason: StopReasonEndTurn,
		},
	})
	chatModel, err := NewEinoChatModelAdapter(fake)
	if err != nil {
		t.Fatalf("NewEinoChatModelAdapter() error = %v", err)
	}

	toolInfo := &schema.ToolInfo{
		Name: "weather",
		Desc: "read current weather",
		ParamsOneOf: schema.NewParamsOneOfByParams(map[string]*schema.ParameterInfo{
			"city": {
				Type:     schema.String,
				Required: true,
			},
		}),
	}
	input := schema.UserMessage("weather in Shenzhen")
	temperature := float32(0.25)
	output, err := chatModel.Generate(
		context.Background(),
		[]*schema.Message{input},
		model.WithTemperature(temperature),
		model.WithMaxTokens(64),
		model.WithTools([]*schema.ToolInfo{toolInfo}),
	)
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if output.Content != "captured" {
		t.Fatalf("Generate() content = %q, want captured", output.Content)
	}

	input.Content = "mutated after call"
	requests := fake.Requests()
	if len(requests) != 1 {
		t.Fatalf("Requests() length = %d, want 1", len(requests))
	}
	request := requests[0]
	if got := request.Messages[0].Content; got != "weather in Shenzhen" {
		t.Fatalf("captured content = %q", got)
	}
	if request.Options.Temperature == nil || *request.Options.Temperature != temperature {
		t.Fatalf("captured temperature = %v", request.Options.Temperature)
	}
	if request.Options.MaxTokens == nil || *request.Options.MaxTokens != 64 {
		t.Fatalf("captured max tokens = %v", request.Options.MaxTokens)
	}
	if len(request.Options.Tools) != 1 || request.Options.Tools[0].Name != "weather" {
		t.Fatalf("captured tools = %#v", request.Options.Tools)
	}
	if !json.Valid(request.Options.Tools[0].InputSchema) {
		t.Fatalf("captured tool schema is invalid: %q", request.Options.Tools[0].InputSchema)
	}

	request.Messages[0].Content = "mutated capture copy"
	request.Options.Tools[0].InputSchema[0] = '['
	secondRead := fake.Requests()
	if secondRead[0].Messages[0].Content != "weather in Shenzhen" {
		t.Fatal("Requests() exposed mutable message capture")
	}
	if !json.Valid(secondRead[0].Options.Tools[0].InputSchema) {
		t.Fatal("Requests() exposed mutable tool schema capture")
	}
}

func TestEinoProviderWrapsExistingBaseChatModel(t *testing.T) {
	baseModel := &recordingEinoModel{
		output: &schema.Message{
			Role: schema.Assistant,
			ToolCalls: []schema.ToolCall{
				{
					ID:   "call-2",
					Type: "function",
					Function: schema.FunctionCall{
						Name:      "weather",
						Arguments: `{"city":"Shenzhen"}`,
					},
				},
			},
			ResponseMeta: &schema.ResponseMeta{
				FinishReason: "tool_calls",
				Usage: &schema.TokenUsage{
					PromptTokens:     11,
					CompletionTokens: 4,
					TotalTokens:      15,
				},
			},
		},
	}
	provider, err := NewEinoProvider(baseModel)
	if err != nil {
		t.Fatalf("NewEinoProvider() error = %v", err)
	}
	temperature := float32(0.1)
	response, err := provider.Generate(context.Background(), Request{
		Messages: []Message{
			{Role: RoleSystem, Content: "use tools"},
			{Role: RoleUser, Content: "weather"},
		},
		Options: RequestOptions{
			Temperature: &temperature,
			Tools: []ToolDefinition{
				{
					Name:        "weather",
					Description: "read current weather",
					InputSchema: json.RawMessage(`{
						"type": "object",
						"properties": {"city": {"type": "string"}},
						"required": ["city"]
					}`),
				},
			},
			ToolChoice:       ToolChoiceAuto,
			AllowedToolNames: []string{"weather"},
		},
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}

	if len(baseModel.input) != 2 || baseModel.input[1].Content != "weather" {
		t.Fatalf("wrapped Eino input = %#v", baseModel.input)
	}
	if baseModel.options == nil || baseModel.options.Temperature == nil ||
		*baseModel.options.Temperature != temperature {
		t.Fatalf("wrapped Eino temperature = %#v", baseModel.options)
	}
	if len(baseModel.options.Tools) != 1 || baseModel.options.Tools[0].Name != "weather" {
		t.Fatalf("wrapped Eino tools = %#v", baseModel.options.Tools)
	}
	if baseModel.options.ToolChoice == nil ||
		*baseModel.options.ToolChoice != schema.ToolChoiceAllowed {
		t.Fatalf("wrapped Eino tool choice = %#v", baseModel.options.ToolChoice)
	}
	if len(response.Message.ToolCalls) != 1 ||
		response.Message.ToolCalls[0].ID != "call-2" ||
		response.Message.ToolCalls[0].Name != "weather" {
		t.Fatalf("provider tool calls = %#v", response.Message.ToolCalls)
	}
	if response.StopReason != StopReasonToolCall {
		t.Fatalf("StopReason = %q, want %q", response.StopReason, StopReasonToolCall)
	}
	if response.Usage == nil || response.Usage.TotalTokens != 15 {
		t.Fatalf("Usage = %#v", response.Usage)
	}
}

func TestFakeProviderReturnsToolCallThroughEinoAdapter(t *testing.T) {
	callIndex := 0
	fake := NewFakeProvider(FakeStep{
		Response: &Response{
			Message: Message{
				Role: RoleAssistant,
				ToolCalls: []ToolCall{
					{
						ID:        "call-1",
						Index:     &callIndex,
						Type:      "function",
						Name:      "calculator",
						Arguments: json.RawMessage(`{"expression":"1+1"}`),
					},
				},
			},
			StopReason: StopReasonToolCall,
			Usage: &Usage{
				InputTokens:  10,
				OutputTokens: 5,
				TotalTokens:  15,
			},
		},
	})
	chatModel, err := NewEinoChatModelAdapter(fake)
	if err != nil {
		t.Fatalf("NewEinoChatModelAdapter() error = %v", err)
	}

	output, err := chatModel.Generate(
		context.Background(),
		[]*schema.Message{schema.UserMessage("1+1")},
	)
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if len(output.ToolCalls) != 1 {
		t.Fatalf("tool call count = %d, want 1", len(output.ToolCalls))
	}
	call := output.ToolCalls[0]
	if call.ID != "call-1" || call.Function.Name != "calculator" {
		t.Fatalf("tool call = %#v", call)
	}
	if call.Index == nil || *call.Index != 0 {
		t.Fatalf("tool call index = %#v, want 0", call.Index)
	}
	if call.Function.Arguments != `{"expression":"1+1"}` {
		t.Fatalf("tool arguments = %q", call.Function.Arguments)
	}
	if output.ResponseMeta == nil || output.ResponseMeta.FinishReason != "tool_calls" {
		t.Fatalf("response meta = %#v", output.ResponseMeta)
	}
	if output.ResponseMeta.Usage == nil || output.ResponseMeta.Usage.TotalTokens != 15 {
		t.Fatalf("usage = %#v", output.ResponseMeta.Usage)
	}
}

func TestFakeProviderStreamsThroughEinoAdapter(t *testing.T) {
	callIndex := 0
	fake := NewFakeProvider(FakeStep{
		Chunks: []*Response{
			{
				Message: Message{
					Role: RoleAssistant,
					ToolCalls: []ToolCall{
						{
							Index:     &callIndex,
							Type:      "function",
							ID:        "call-stream",
							Name:      "calculator",
							Arguments: json.RawMessage(`{"expression":"2+2"}`),
						},
					},
				},
				StopReason: StopReasonToolCall,
			},
		},
	})
	chatModel, err := NewEinoChatModelAdapter(fake)
	if err != nil {
		t.Fatalf("NewEinoChatModelAdapter() error = %v", err)
	}

	stream, err := chatModel.Stream(
		context.Background(),
		[]*schema.Message{schema.UserMessage("2+2")},
	)
	if err != nil {
		t.Fatalf("Stream() error = %v", err)
	}
	defer stream.Close()

	chunk, err := stream.Recv()
	if err != nil {
		t.Fatalf("Recv() error = %v", err)
	}
	if len(chunk.ToolCalls) != 1 {
		t.Fatalf("stream tool call count = %d, want 1", len(chunk.ToolCalls))
	}
	call := chunk.ToolCalls[0]
	if call.Index == nil || *call.Index != 0 {
		t.Fatalf("stream tool index = %#v, want 0", call.Index)
	}
	if call.ID != "call-stream" || call.Function.Name != "calculator" {
		t.Fatalf("stream tool call = %#v", call)
	}
	if _, err := stream.Recv(); !errors.Is(err, io.EOF) {
		t.Fatalf("second Recv() error = %v, want io.EOF", err)
	}
}

func TestFakeProviderInjectsNormalizedError(t *testing.T) {
	upstreamErr := errors.New("provider unavailable")
	fake := NewFakeProvider(FakeStep{Err: upstreamErr})
	chatModel, err := NewEinoChatModelAdapter(fake)
	if err != nil {
		t.Fatalf("NewEinoChatModelAdapter() error = %v", err)
	}

	_, err = chatModel.Generate(
		context.Background(),
		[]*schema.Message{schema.UserMessage("hello")},
	)
	if err == nil {
		t.Fatal("Generate() error = nil, want provider error")
	}
	var providerErr *ProviderError
	if !errors.As(err, &providerErr) {
		t.Fatalf("Generate() error type = %T, want *ProviderError", err)
	}
	if providerErr.Code != ErrorCodeUpstream {
		t.Fatalf("ProviderError.Code = %q, want %q", providerErr.Code, ErrorCodeUpstream)
	}
	if !errors.Is(err, upstreamErr) {
		t.Fatalf("Generate() error does not retain upstream cause: %v", err)
	}
}

func TestFakeProviderHonorsInFlightCancellation(t *testing.T) {
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	fake := NewFakeProvider(FakeStep{
		Response: &Response{
			Message: Message{Role: RoleAssistant, Content: "must not be returned"},
		},
		Wait:    gate,
		Started: started,
	})
	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := fake.Generate(ctx, Request{
			Messages: []Message{{Role: RoleUser, Content: "wait"}},
		})
		result <- err
	}()

	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("fake provider did not start")
	}
	cancel()

	select {
	case err := <-result:
		if err == nil {
			t.Fatal("Generate() error = nil after cancellation")
		}
		var providerErr *ProviderError
		if !errors.As(err, &providerErr) {
			t.Fatalf("Generate() error type = %T, want *ProviderError", err)
		}
		if providerErr.Code != ErrorCodeCanceled {
			t.Fatalf("ProviderError.Code = %q, want %q", providerErr.Code, ErrorCodeCanceled)
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Generate() error does not retain context.Canceled: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("Generate() did not stop after cancellation")
	}
}
