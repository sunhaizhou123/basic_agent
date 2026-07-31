package ctxmgr

import "fmt"

// TrimMode controls which soft limits run before the mandatory token guard.
// The final token guard always runs while context management is enabled.
type TrimMode string

const (
	TrimModeMessage TrimMode = "message"
	TrimModeToken   TrimMode = "token"
	TrimModeHybrid  TrimMode = "hybrid"
)

// SummaryConfig configures LLM-backed rolling summaries.
type SummaryConfig struct {
	Enabled         bool
	TriggerRatio    float64
	KeepRecentRatio float64
	TargetRatio     float64
	MaxInputTokens  int
}

func (c SummaryConfig) Validate() error {
	if c.TriggerRatio <= 0 || c.TriggerRatio > 1 {
		return fmt.Errorf("summary trigger_ratio must be in (0, 1], got %f", c.TriggerRatio)
	}
	if c.KeepRecentRatio <= 0 || c.KeepRecentRatio >= 1 {
		return fmt.Errorf("summary keep_recent_ratio must be in (0, 1), got %f", c.KeepRecentRatio)
	}
	if c.TargetRatio <= 0 || c.TargetRatio > c.TriggerRatio {
		return fmt.Errorf("summary target_ratio must be in (0, trigger_ratio], got %f (trigger=%f)", c.TargetRatio, c.TriggerRatio)
	}
	if c.KeepRecentRatio >= c.TargetRatio {
		return fmt.Errorf("summary keep_recent_ratio(%f) must be less than target_ratio(%f)", c.KeepRecentRatio, c.TargetRatio)
	}
	if c.MaxInputTokens < 0 {
		return fmt.Errorf("summary max_input_tokens must not be negative, got %d", c.MaxInputTokens)
	}
	return nil
}

func DefaultSummaryConfig() SummaryConfig {
	return SummaryConfig{
		Enabled:         true,
		TriggerRatio:    0.80,
		KeepRecentRatio: 0.20,
		TargetRatio:     0.50,
		MaxInputTokens:  0,
	}
}

// ToolResultConfig configures deterministic compaction of individual tool
// result messages before summarization and trimming.
type ToolResultConfig struct {
	MaxTokens int
}

func DefaultToolResultConfig() ToolResultConfig {
	return ToolResultConfig{MaxTokens: 8000}
}

type TokenCounterMode string

const (
	TokenCounterModeAuto     TokenCounterMode = "auto"
	TokenCounterModeEstimate TokenCounterMode = "estimate"
	TokenCounterModeBPE      TokenCounterMode = "bpe"
)

// ContextConfig is the complete context-window policy. MaxContextTokens is
// used directly as the total model-input budget.
type ContextConfig struct {
	Enabled          bool
	MaxContextTokens int
	TrimMode         TrimMode
	MaxMessages      int
	Summary          SummaryConfig
	ToolResult       ToolResultConfig
	TokenCounterMode TokenCounterMode
}

// InputBudget is the configured maximum complete model input.
func (c ContextConfig) InputBudget() int {
	return c.MaxContextTokens
}

// MessageBudget returns the portion available to messages after real
// per-invocation input outside the message list, such as tool schemas.
func (c ContextConfig) MessageBudget(additionalTokens int) int {
	budget := c.InputBudget() - additionalTokens
	if budget < 0 {
		return 0
	}
	return budget
}

func (c ContextConfig) Validate() error {
	if c.MaxContextTokens <= 0 {
		return fmt.Errorf("max_context_tokens must be positive, got %d", c.MaxContextTokens)
	}
	if c.MaxMessages < 0 {
		return fmt.Errorf("max_messages must not be negative, got %d", c.MaxMessages)
	}
	switch c.TrimMode {
	case TrimModeMessage, TrimModeToken, TrimModeHybrid:
	default:
		return fmt.Errorf("trim_mode must be one of message/token/hybrid, got %q", c.TrimMode)
	}
	switch c.TokenCounterMode {
	case TokenCounterModeAuto, TokenCounterModeEstimate, TokenCounterModeBPE:
	default:
		return fmt.Errorf("token_counter_mode must be auto/estimate/bpe, got %q", c.TokenCounterMode)
	}
	if c.Summary.Enabled {
		if err := c.Summary.Validate(); err != nil {
			return fmt.Errorf("summary config: %w", err)
		}
	}
	if c.ToolResult.MaxTokens < 0 {
		return fmt.Errorf("tool_result.max_tokens must not be negative, got %d", c.ToolResult.MaxTokens)
	}
	return nil
}

func DefaultContextConfig() ContextConfig {
	return ContextConfig{
		Enabled:          true,
		MaxContextTokens: 200000,
		TrimMode:         TrimModeHybrid,
		MaxMessages:      400,
		Summary:          DefaultSummaryConfig(),
		ToolResult:       DefaultToolResultConfig(),
		TokenCounterMode: TokenCounterModeAuto,
	}
}
