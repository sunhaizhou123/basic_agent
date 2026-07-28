package modelprovider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
)

// EinoProvider adapts an existing Eino BaseChatModel (including the Eino
// OpenAI implementation) to the provider-neutral application contract.
type EinoProvider struct {
	providerName string
	chatModel    model.BaseChatModel
}

// NewEinoProvider wraps an Eino model without copying or reimplementing its SDK.
func NewEinoProvider(chatModel model.BaseChatModel) (*EinoProvider, error) {
	return newNamedEinoProvider("eino", chatModel)
}

func newNamedEinoProvider(providerName string, chatModel model.BaseChatModel) (*EinoProvider, error) {
	if chatModel == nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidRequest,
			providerName,
			"initialize",
			"chat model is nil",
			nil,
		)
	}
	return &EinoProvider{providerName: providerName, chatModel: chatModel}, nil
}

func (p *EinoProvider) Generate(ctx context.Context, request Request) (*Response, error) {
	if err := ctx.Err(); err != nil {
		return nil, normalizeError(p.providerName, "generate", err)
	}

	messages, options, err := requestToEino(request)
	if err != nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidRequest,
			p.providerName,
			"generate",
			err.Error(),
			err,
		)
	}
	message, err := p.chatModel.Generate(ctx, messages, options...)
	if err != nil {
		return nil, normalizeError(p.providerName, "generate", err)
	}
	response, err := responseFromEino(message)
	if err != nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidResponse,
			p.providerName,
			"generate",
			err.Error(),
			err,
		)
	}
	return response, nil
}

func (p *EinoProvider) Stream(ctx context.Context, request Request) (Stream, error) {
	if err := ctx.Err(); err != nil {
		return nil, normalizeError(p.providerName, "stream", err)
	}

	messages, options, err := requestToEino(request)
	if err != nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidRequest,
			p.providerName,
			"stream",
			err.Error(),
			err,
		)
	}
	reader, err := p.chatModel.Stream(ctx, messages, options...)
	if err != nil {
		return nil, normalizeError(p.providerName, "stream", err)
	}
	if reader == nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidResponse,
			p.providerName,
			"stream",
			"chat model returned a nil stream",
			nil,
		)
	}
	return &einoResponseStream{
		providerName: p.providerName,
		reader:       reader,
	}, nil
}

type einoResponseStream struct {
	providerName string
	reader       *schema.StreamReader[*schema.Message]
	closeOnce    sync.Once
}

func (s *einoResponseStream) Recv() (*Response, error) {
	message, err := s.reader.Recv()
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, io.EOF
		}
		return nil, normalizeError(s.providerName, "stream.receive", err)
	}
	response, err := responseFromEino(message)
	if err != nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidResponse,
			s.providerName,
			"stream.receive",
			err.Error(),
			err,
		)
	}
	return response, nil
}

func (s *einoResponseStream) Close() {
	if s == nil || s.reader == nil {
		return
	}
	s.closeOnce.Do(s.reader.Close)
}

// EinoChatModelAdapter makes any Provider usable by Eino ADK. It implements
// ToolCallingChatModel so WithTools returns an immutable per-tool-set adapter.
type EinoChatModelAdapter struct {
	provider   Provider
	boundTools []ToolDefinition
}

var _ model.ToolCallingChatModel = (*EinoChatModelAdapter)(nil)

// NewEinoChatModelAdapter bridges a provider into the interface expected by
// adk.NewChatModelAgent.
func NewEinoChatModelAdapter(provider Provider) (*EinoChatModelAdapter, error) {
	if provider == nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidRequest,
			"eino-adapter",
			"initialize",
			"provider is nil",
			nil,
		)
	}
	return &EinoChatModelAdapter{provider: provider}, nil
}

func (a *EinoChatModelAdapter) Generate(
	ctx context.Context,
	input []*schema.Message,
	opts ...model.Option,
) (*schema.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, normalizeError("eino-adapter", "generate", err)
	}

	request, err := requestFromEino(input, a.boundTools, opts...)
	if err != nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidRequest,
			"eino-adapter",
			"generate",
			err.Error(),
			err,
		)
	}
	response, err := a.provider.Generate(ctx, request)
	if err != nil {
		return nil, normalizeError("eino-adapter", "generate", err)
	}
	message, err := responseToEino(response)
	if err != nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidResponse,
			"eino-adapter",
			"generate",
			err.Error(),
			err,
		)
	}
	return message, nil
}

func (a *EinoChatModelAdapter) Stream(
	ctx context.Context,
	input []*schema.Message,
	opts ...model.Option,
) (*schema.StreamReader[*schema.Message], error) {
	if err := ctx.Err(); err != nil {
		return nil, normalizeError("eino-adapter", "stream", err)
	}

	request, err := requestFromEino(input, a.boundTools, opts...)
	if err != nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidRequest,
			"eino-adapter",
			"stream",
			err.Error(),
			err,
		)
	}
	stream, err := a.provider.Stream(ctx, request)
	if err != nil {
		return nil, normalizeError("eino-adapter", "stream", err)
	}
	if stream == nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidResponse,
			"eino-adapter",
			"stream",
			"provider returned a nil stream",
			nil,
		)
	}

	reader, writer := schema.Pipe[*schema.Message](1)
	go func() {
		defer writer.Close()
		defer stream.Close()

		for {
			response, receiveErr := stream.Recv()
			if receiveErr != nil {
				if !errors.Is(receiveErr, io.EOF) {
					writer.Send(nil, normalizeError("eino-adapter", "stream.receive", receiveErr))
				}
				return
			}
			message, convertErr := responseToEino(response)
			if convertErr != nil {
				writer.Send(nil, newBoundaryError(
					ErrorCodeInvalidResponse,
					"eino-adapter",
					"stream.receive",
					convertErr.Error(),
					convertErr,
				))
				return
			}
			if writer.Send(message, nil) {
				return
			}
		}
	}()
	return reader, nil
}

func (a *EinoChatModelAdapter) WithTools(tools []*schema.ToolInfo) (model.ToolCallingChatModel, error) {
	toolDefs, err := toolDefinitionsFromEino(tools)
	if err != nil {
		return nil, newBoundaryError(
			ErrorCodeInvalidRequest,
			"eino-adapter",
			"bind_tools",
			fmt.Sprintf("convert tools: %v", err),
			err,
		)
	}
	return &EinoChatModelAdapter{
		provider:   a.provider,
		boundTools: toolDefs,
	}, nil
}
