package ctxmgr

import (
	"context"
	"fmt"

	"github.com/cloudwego/eino/schema"
)

type ToolResultCompactor interface {
	Compact(ctx context.Context, result *schema.Message, maxTokens int) (*schema.Message, error)
}

// HeadTailToolResultCompactor preserves the beginning and end of oversized
// tool output and inserts an explicit omission marker. It never changes tool
// correlation fields and never mutates the input message.
type HeadTailToolResultCompactor struct {
	counter TokenCounter
}

func NewToolResultCompactor(counter TokenCounter) *HeadTailToolResultCompactor {
	return &HeadTailToolResultCompactor{counter: counter}
}

func (c *HeadTailToolResultCompactor) Compact(ctx context.Context, result *schema.Message, maxTokens int) (*schema.Message, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c == nil || c.counter == nil {
		return nil, fmt.Errorf("%w: token counter is required", ErrToolResultCompactionFailed)
	}
	if result == nil || result.Role != schema.Tool {
		return nil, fmt.Errorf("%w: only tool messages can be compacted", ErrToolResultCompactionFailed)
	}
	if maxTokens <= 0 {
		return cloneMessage(result), nil
	}
	originalTokens, err := c.counter.CountMessage(result)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrToolResultCompactionFailed, err)
	}
	if originalTokens <= maxTokens {
		return cloneMessage(result), nil
	}

	runes := []rune(result.Content)
	if len(runes) == 0 {
		return nil, fmt.Errorf("%w: protocol fields alone use %d tokens (limit %d)", ErrToolResultCompactionFailed, originalTokens, maxTokens)
	}
	marker := fmt.Sprintf("\n...[tool result compacted: original_tokens=%d]...\n", originalTokens)
	best := ""
	low, high := 0, len(runes)
	for low <= high {
		retained := low + (high-low)/2
		head := (retained + 1) / 2
		tail := retained / 2
		candidate := string(runes[:head]) + marker
		if tail > 0 {
			candidate += string(runes[len(runes)-tail:])
		}
		cloned := cloneMessage(result)
		cloned.Content = candidate
		tokens, countErr := c.counter.CountMessage(cloned)
		if countErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrToolResultCompactionFailed, countErr)
		}
		if tokens <= maxTokens {
			best = candidate
			low = retained + 1
		} else {
			high = retained - 1
		}
	}
	if best == "" {
		return nil, fmt.Errorf("%w: compaction marker and protocol fields exceed %d tokens", ErrToolResultCompactionFailed, maxTokens)
	}
	compacted := cloneMessage(result)
	compacted.Content = best
	if compacted.Extra == nil {
		compacted.Extra = make(map[string]any)
	}
	compacted.Extra["context_compacted"] = true
	compacted.Extra["context_original_tokens"] = originalTokens
	return compacted, nil
}
