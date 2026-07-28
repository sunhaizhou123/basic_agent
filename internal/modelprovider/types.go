package modelprovider

import (
	"context"
	"encoding/json"
)

// Role identifies the participant that produced a message.
type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Message is the provider-neutral text and tool-calling message format used by
// the application. Tool results use RoleTool and correlate to a prior call via
// ToolCallID.
type Message struct {
	Role             Role
	Content          string
	Name             string
	ToolCalls        []ToolCall
	ToolCallID       string
	ToolName         string
	ReasoningContent string
	Metadata         map[string]any
}

// ToolCall is a model request to invoke one registered tool. Arguments contains
// the original JSON emitted by the model and is deliberately not trusted or
// validated at the provider boundary.
type ToolCall struct {
	ID        string
	Index     *int
	Type      string
	Name      string
	Arguments json.RawMessage
	Metadata  map[string]any
}

// ToolDefinition is the provider-neutral tool schema sent to a model.
type ToolDefinition struct {
	Name        string
	Description string
	InputSchema json.RawMessage
	Metadata    map[string]any
}

// ToolChoice controls whether the model may emit a tool call.
type ToolChoice string

const (
	ToolChoiceUnspecified ToolChoice = ""
	ToolChoiceAuto        ToolChoice = "auto"
	ToolChoiceNone        ToolChoice = "none"
	ToolChoiceRequired    ToolChoice = "required"
)

// RequestOptions contains portable model invocation controls. Nil slices and
// pointers mean "use the provider default"; non-nil empty slices explicitly
// clear that option.
type RequestOptions struct {
	Model            string
	Temperature      *float32
	TopP             *float32
	MaxTokens        *int
	Stop             []string
	Tools            []ToolDefinition
	DeferredTools    []ToolDefinition
	ToolSearchTool   *ToolDefinition
	ToolChoice       ToolChoice
	AllowedToolNames []string
}

// Request is one complete model invocation.
type Request struct {
	Messages []Message
	Options  RequestOptions
}

// StopReason is the normalized reason a provider stopped generating.
type StopReason string

const (
	StopReasonUnknown       StopReason = "unknown"
	StopReasonEndTurn       StopReason = "end_turn"
	StopReasonToolCall      StopReason = "tool_call"
	StopReasonMaxTokens     StopReason = "max_tokens"
	StopReasonContentFilter StopReason = "content_filter"
)

// Usage normalizes token accounting across providers.
type Usage struct {
	InputTokens       int
	OutputTokens      int
	TotalTokens       int
	CachedInputTokens int
	ReasoningTokens   int
}

// Response is one model response or stream chunk. ProviderStopReason retains
// the provider's exact value when it cannot be represented by StopReason.
type Response struct {
	Message            Message
	StopReason         StopReason
	ProviderStopReason string
	Usage              *Usage
}

// Stream is the provider-neutral streaming contract.
type Stream interface {
	Recv() (*Response, error)
	Close()
}

// Provider isolates the runtime from a concrete model SDK.
type Provider interface {
	Generate(ctx context.Context, request Request) (*Response, error)
	Stream(ctx context.Context, request Request) (Stream, error)
}

func cloneRequest(in Request) Request {
	out := Request{
		Messages: cloneMessages(in.Messages),
		Options:  cloneRequestOptions(in.Options),
	}
	return out
}

func cloneRequestOptions(in RequestOptions) RequestOptions {
	out := in
	out.Temperature = clonePtr(in.Temperature)
	out.TopP = clonePtr(in.TopP)
	out.MaxTokens = clonePtr(in.MaxTokens)
	out.Stop = cloneSlice(in.Stop)
	out.Tools = cloneToolDefinitions(in.Tools)
	out.DeferredTools = cloneToolDefinitions(in.DeferredTools)
	out.ToolSearchTool = cloneToolDefinitionPtr(in.ToolSearchTool)
	out.AllowedToolNames = cloneSlice(in.AllowedToolNames)
	return out
}

func cloneMessages(in []Message) []Message {
	if in == nil {
		return nil
	}
	out := make([]Message, len(in))
	for i := range in {
		out[i] = cloneMessage(in[i])
	}
	return out
}

func cloneMessage(in Message) Message {
	out := in
	out.Metadata = cloneMap(in.Metadata)
	if in.ToolCalls != nil {
		out.ToolCalls = make([]ToolCall, len(in.ToolCalls))
		for i := range in.ToolCalls {
			out.ToolCalls[i] = cloneToolCall(in.ToolCalls[i])
		}
	}
	return out
}

func cloneToolCall(in ToolCall) ToolCall {
	out := in
	out.Index = clonePtr(in.Index)
	out.Arguments = cloneBytes(in.Arguments)
	out.Metadata = cloneMap(in.Metadata)
	return out
}

func cloneToolDefinitions(in []ToolDefinition) []ToolDefinition {
	if in == nil {
		return nil
	}
	out := make([]ToolDefinition, len(in))
	for i := range in {
		out[i] = cloneToolDefinition(in[i])
	}
	return out
}

func cloneToolDefinition(in ToolDefinition) ToolDefinition {
	out := in
	out.InputSchema = cloneBytes(in.InputSchema)
	out.Metadata = cloneMap(in.Metadata)
	return out
}

func cloneToolDefinitionPtr(in *ToolDefinition) *ToolDefinition {
	if in == nil {
		return nil
	}
	out := cloneToolDefinition(*in)
	return &out
}

func cloneResponse(in *Response) *Response {
	if in == nil {
		return nil
	}
	out := *in
	out.Message = cloneMessage(in.Message)
	if in.Usage != nil {
		usage := *in.Usage
		out.Usage = &usage
	}
	return &out
}

func cloneBytes[T ~[]byte](in T) T {
	if in == nil {
		return nil
	}
	out := make(T, len(in))
	copy(out, in)
	return out
}

func cloneSlice[T any](in []T) []T {
	if in == nil {
		return nil
	}
	out := make([]T, len(in))
	copy(out, in)
	return out
}

func clonePtr[T any](in *T) *T {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, value := range in {
		out[key] = value
	}
	return out
}
