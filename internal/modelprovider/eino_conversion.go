package modelprovider

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

func requestFromEino(input []*schema.Message, boundTools []ToolDefinition, opts ...model.Option) (Request, error) {
	messages := make([]Message, len(input))
	for i := range input {
		message, err := messageFromEino(input[i])
		if err != nil {
			return Request{}, fmt.Errorf("message %d: %w", i, err)
		}
		messages[i] = message
	}

	common := model.GetCommonOptions(nil, opts...)
	options := RequestOptions{
		Temperature:      clonePtr(common.Temperature),
		TopP:             clonePtr(common.TopP),
		MaxTokens:        clonePtr(common.MaxTokens),
		Stop:             cloneSlice(common.Stop),
		AllowedToolNames: cloneSlice(common.AllowedToolNames),
	}
	if common.Model != nil {
		options.Model = *common.Model
	}

	var err error
	if common.Tools != nil {
		options.Tools, err = toolDefinitionsFromEino(common.Tools)
		if err != nil {
			return Request{}, fmt.Errorf("tools: %w", err)
		}
	} else {
		options.Tools = cloneToolDefinitions(boundTools)
	}
	if common.DeferredTools != nil {
		options.DeferredTools, err = toolDefinitionsFromEino(common.DeferredTools)
		if err != nil {
			return Request{}, fmt.Errorf("deferred tools: %w", err)
		}
	}
	if common.ToolSearchTool != nil {
		toolDef, convertErr := toolDefinitionFromEino(common.ToolSearchTool)
		if convertErr != nil {
			return Request{}, fmt.Errorf("tool search tool: %w", convertErr)
		}
		options.ToolSearchTool = &toolDef
	}
	if common.ToolChoice != nil {
		options.ToolChoice, err = toolChoiceFromEino(*common.ToolChoice)
		if err != nil {
			return Request{}, err
		}
	}

	return Request{Messages: messages, Options: options}, nil
}

func requestToEino(request Request) ([]*schema.Message, []model.Option, error) {
	messages := make([]*schema.Message, len(request.Messages))
	for i := range request.Messages {
		message, err := messageToEino(request.Messages[i])
		if err != nil {
			return nil, nil, fmt.Errorf("message %d: %w", i, err)
		}
		messages[i] = message
	}

	options, err := requestOptionsToEino(request.Options)
	if err != nil {
		return nil, nil, err
	}
	return messages, options, nil
}

func requestOptionsToEino(options RequestOptions) ([]model.Option, error) {
	result := make([]model.Option, 0, 10)
	if options.Model != "" {
		result = append(result, model.WithModel(options.Model))
	}
	if options.Temperature != nil {
		result = append(result, model.WithTemperature(*options.Temperature))
	}
	if options.TopP != nil {
		result = append(result, model.WithTopP(*options.TopP))
	}
	if options.MaxTokens != nil {
		result = append(result, model.WithMaxTokens(*options.MaxTokens))
	}
	if options.Stop != nil {
		result = append(result, model.WithStop(cloneSlice(options.Stop)))
	}

	if options.Tools != nil {
		tools, err := toolDefinitionsToEino(options.Tools)
		if err != nil {
			return nil, fmt.Errorf("tools: %w", err)
		}
		result = append(result, model.WithTools(tools))
	}
	if options.DeferredTools != nil {
		tools, err := toolDefinitionsToEino(options.DeferredTools)
		if err != nil {
			return nil, fmt.Errorf("deferred tools: %w", err)
		}
		result = append(result, model.WithDeferredTools(tools))
	}
	if options.ToolSearchTool != nil {
		toolInfo, err := toolDefinitionToEino(*options.ToolSearchTool)
		if err != nil {
			return nil, fmt.Errorf("tool search tool: %w", err)
		}
		result = append(result, model.WithToolSearchTool(toolInfo))
	}
	if options.ToolChoice != ToolChoiceUnspecified {
		choice, err := toolChoiceToEino(options.ToolChoice)
		if err != nil {
			return nil, err
		}
		result = append(result, model.WithToolChoice(choice, cloneSlice(options.AllowedToolNames)...))
	}
	return result, nil
}

func messageFromEino(input *schema.Message) (Message, error) {
	if input == nil {
		return Message{}, fmt.Errorf("message is nil")
	}
	if len(input.MultiContent) > 0 || len(input.UserInputMultiContent) > 0 || len(input.AssistantGenMultiContent) > 0 {
		return Message{}, fmt.Errorf("multimodal messages are not supported by the provider-neutral protocol")
	}

	role, err := roleFromEino(input.Role)
	if err != nil {
		return Message{}, err
	}
	output := Message{
		Role:             role,
		Content:          input.Content,
		Name:             input.Name,
		ToolCallID:       input.ToolCallID,
		ToolName:         input.ToolName,
		ReasoningContent: input.ReasoningContent,
		Metadata:         cloneMap(input.Extra),
	}
	if input.ToolCalls != nil {
		output.ToolCalls = make([]ToolCall, len(input.ToolCalls))
		for i := range input.ToolCalls {
			call := input.ToolCalls[i]
			output.ToolCalls[i] = ToolCall{
				ID:        call.ID,
				Index:     clonePtr(call.Index),
				Type:      call.Type,
				Name:      call.Function.Name,
				Arguments: cloneBytes(json.RawMessage(call.Function.Arguments)),
				Metadata:  cloneMap(call.Extra),
			}
		}
	}
	return output, nil
}

func messageToEino(input Message) (*schema.Message, error) {
	role, err := roleToEino(input.Role)
	if err != nil {
		return nil, err
	}
	output := &schema.Message{
		Role:             role,
		Content:          input.Content,
		Name:             input.Name,
		ToolCallID:       input.ToolCallID,
		ToolName:         input.ToolName,
		ReasoningContent: input.ReasoningContent,
		Extra:            cloneMap(input.Metadata),
	}
	if input.ToolCalls != nil {
		output.ToolCalls = make([]schema.ToolCall, len(input.ToolCalls))
		for i := range input.ToolCalls {
			call := input.ToolCalls[i]
			callType := call.Type
			if callType == "" {
				callType = "function"
			}
			output.ToolCalls[i] = schema.ToolCall{
				ID:    call.ID,
				Index: clonePtr(call.Index),
				Type:  callType,
				Function: schema.FunctionCall{
					Name:      call.Name,
					Arguments: string(call.Arguments),
				},
				Extra: cloneMap(call.Metadata),
			}
		}
	}
	return output, nil
}

func responseFromEino(input *schema.Message) (*Response, error) {
	message, err := messageFromEino(input)
	if err != nil {
		return nil, err
	}
	response := &Response{
		Message:    message,
		StopReason: StopReasonUnknown,
	}
	if input.ResponseMeta == nil {
		if len(message.ToolCalls) > 0 {
			response.StopReason = StopReasonToolCall
		}
		return response, nil
	}

	response.ProviderStopReason = input.ResponseMeta.FinishReason
	response.StopReason = normalizeStopReason(input.ResponseMeta.FinishReason, len(message.ToolCalls) > 0)
	if input.ResponseMeta.Usage != nil {
		response.Usage = &Usage{
			InputTokens:       input.ResponseMeta.Usage.PromptTokens,
			OutputTokens:      input.ResponseMeta.Usage.CompletionTokens,
			TotalTokens:       input.ResponseMeta.Usage.TotalTokens,
			CachedInputTokens: input.ResponseMeta.Usage.PromptTokenDetails.CachedTokens,
			ReasoningTokens:   input.ResponseMeta.Usage.CompletionTokensDetails.ReasoningTokens,
		}
	}
	return response, nil
}

func responseToEino(input *Response) (*schema.Message, error) {
	if input == nil {
		return nil, fmt.Errorf("response is nil")
	}
	message := input.Message
	if message.Role == "" {
		message.Role = RoleAssistant
	}
	output, err := messageToEino(message)
	if err != nil {
		return nil, err
	}

	finishReason := input.ProviderStopReason
	if finishReason == "" {
		finishReason = stopReasonToEino(input.StopReason)
	}
	if finishReason != "" || input.Usage != nil {
		output.ResponseMeta = &schema.ResponseMeta{FinishReason: finishReason}
		if input.Usage != nil {
			output.ResponseMeta.Usage = &schema.TokenUsage{
				PromptTokens:     input.Usage.InputTokens,
				CompletionTokens: input.Usage.OutputTokens,
				TotalTokens:      input.Usage.TotalTokens,
				PromptTokenDetails: schema.PromptTokenDetails{
					CachedTokens: input.Usage.CachedInputTokens,
				},
				CompletionTokensDetails: schema.CompletionTokensDetails{
					ReasoningTokens: input.Usage.ReasoningTokens,
				},
			}
		}
	}
	return output, nil
}

func roleFromEino(role schema.RoleType) (Role, error) {
	switch role {
	case schema.System:
		return RoleSystem, nil
	case schema.User:
		return RoleUser, nil
	case schema.Assistant:
		return RoleAssistant, nil
	case schema.Tool:
		return RoleTool, nil
	default:
		return "", fmt.Errorf("unsupported Eino role %q", role)
	}
}

func roleToEino(role Role) (schema.RoleType, error) {
	switch role {
	case RoleSystem:
		return schema.System, nil
	case RoleUser:
		return schema.User, nil
	case RoleAssistant:
		return schema.Assistant, nil
	case RoleTool:
		return schema.Tool, nil
	default:
		return "", fmt.Errorf("unsupported provider role %q", role)
	}
}

func toolDefinitionsFromEino(input []*schema.ToolInfo) ([]ToolDefinition, error) {
	if input == nil {
		return nil, nil
	}
	output := make([]ToolDefinition, len(input))
	for i := range input {
		toolDef, err := toolDefinitionFromEino(input[i])
		if err != nil {
			return nil, fmt.Errorf("tool %d: %w", i, err)
		}
		output[i] = toolDef
	}
	return output, nil
}

func toolDefinitionFromEino(input *schema.ToolInfo) (ToolDefinition, error) {
	if input == nil {
		return ToolDefinition{}, fmt.Errorf("tool definition is nil")
	}
	if strings.TrimSpace(input.Name) == "" {
		return ToolDefinition{}, fmt.Errorf("tool name is empty")
	}

	output := ToolDefinition{
		Name:        input.Name,
		Description: input.Desc,
		Metadata:    cloneMap(input.Extra),
	}
	if input.ParamsOneOf != nil {
		jsonSchema, err := input.ParamsOneOf.ToJSONSchema()
		if err != nil {
			return ToolDefinition{}, fmt.Errorf("convert input schema: %w", err)
		}
		raw, err := json.Marshal(jsonSchema)
		if err != nil {
			return ToolDefinition{}, fmt.Errorf("marshal input schema: %w", err)
		}
		output.InputSchema = raw
	}
	return output, nil
}

func toolDefinitionsToEino(input []ToolDefinition) ([]*schema.ToolInfo, error) {
	if input == nil {
		return nil, nil
	}
	output := make([]*schema.ToolInfo, len(input))
	for i := range input {
		toolInfo, err := toolDefinitionToEino(input[i])
		if err != nil {
			return nil, fmt.Errorf("tool %d: %w", i, err)
		}
		output[i] = toolInfo
	}
	return output, nil
}

func toolDefinitionToEino(input ToolDefinition) (*schema.ToolInfo, error) {
	if strings.TrimSpace(input.Name) == "" {
		return nil, fmt.Errorf("tool name is empty")
	}

	output := &schema.ToolInfo{
		Name:  input.Name,
		Desc:  input.Description,
		Extra: cloneMap(input.Metadata),
	}
	if input.InputSchema == nil {
		return output, nil
	}
	if !json.Valid(input.InputSchema) {
		return nil, fmt.Errorf("input schema is not valid JSON")
	}

	wire := struct {
		HasParamsOneOf bool            `json:"has_params_one_of"`
		JSONSchema     json.RawMessage `json:"json_schema"`
	}{
		HasParamsOneOf: true,
		JSONSchema:     input.InputSchema,
	}
	encoded, err := json.Marshal(wire)
	if err != nil {
		return nil, fmt.Errorf("marshal input schema wrapper: %w", err)
	}
	var schemaCarrier schema.ToolInfo
	if err := json.Unmarshal(encoded, &schemaCarrier); err != nil {
		return nil, fmt.Errorf("decode input schema: %w", err)
	}
	output.ParamsOneOf = schemaCarrier.ParamsOneOf
	return output, nil
}

func toolChoiceFromEino(input schema.ToolChoice) (ToolChoice, error) {
	switch input {
	case schema.ToolChoiceAllowed:
		return ToolChoiceAuto, nil
	case schema.ToolChoiceForbidden:
		return ToolChoiceNone, nil
	case schema.ToolChoiceForced:
		return ToolChoiceRequired, nil
	default:
		return ToolChoiceUnspecified, fmt.Errorf("unsupported Eino tool choice %q", input)
	}
}

func toolChoiceToEino(input ToolChoice) (schema.ToolChoice, error) {
	switch input {
	case ToolChoiceAuto:
		return schema.ToolChoiceAllowed, nil
	case ToolChoiceNone:
		return schema.ToolChoiceForbidden, nil
	case ToolChoiceRequired:
		return schema.ToolChoiceForced, nil
	default:
		return "", fmt.Errorf("unsupported provider tool choice %q", input)
	}
}

func normalizeStopReason(input string, hasToolCalls bool) StopReason {
	switch strings.ToLower(input) {
	case "stop", "end_turn", "end":
		return StopReasonEndTurn
	case "tool_calls", "tool_call", "function_call":
		return StopReasonToolCall
	case "length", "max_tokens", "max_output_tokens":
		return StopReasonMaxTokens
	case "content_filter", "safety":
		return StopReasonContentFilter
	case "":
		if hasToolCalls {
			return StopReasonToolCall
		}
		return StopReasonUnknown
	default:
		return StopReasonUnknown
	}
}

func stopReasonToEino(input StopReason) string {
	switch input {
	case StopReasonEndTurn:
		return "stop"
	case StopReasonToolCall:
		return "tool_calls"
	case StopReasonMaxTokens:
		return "length"
	case StopReasonContentFilter:
		return "content_filter"
	default:
		return ""
	}
}
