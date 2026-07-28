package modelprovider

import (
	"context"
	"net/http"
	"time"

	einopenai "github.com/cloudwego/eino-ext/components/model/openai"
)

// OpenAIConfig contains only the application configuration needed to construct
// the existing Eino OpenAI model. API keys remain caller-supplied (normally
// from environment-backed configuration) and are never logged by this package.
type OpenAIConfig struct {
	APIKey     string
	BaseURL    string
	Model      string
	Timeout    time.Duration
	HTTPClient *http.Client
}

// NewOpenAIProvider builds the existing Eino OpenAI implementation and exposes
// it through the provider-neutral contract.
func NewOpenAIProvider(ctx context.Context, config OpenAIConfig) (*EinoProvider, error) {
	if err := ctx.Err(); err != nil {
		return nil, normalizeError("openai", "initialize", err)
	}
	chatModel, err := einopenai.NewChatModel(ctx, &einopenai.ChatModelConfig{
		APIKey:     config.APIKey,
		BaseURL:    config.BaseURL,
		Model:      config.Model,
		Timeout:    config.Timeout,
		HTTPClient: config.HTTPClient,
	})
	if err != nil {
		return nil, normalizeError("openai", "initialize", err)
	}
	return newNamedEinoProvider("openai", chatModel)
}
