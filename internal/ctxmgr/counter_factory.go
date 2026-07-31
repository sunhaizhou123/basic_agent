package ctxmgr

import "fmt"

// NewTokenCounter applies the configured accuracy policy. Auto falls back to
// estimation, while BPE mode is strict and refuses a missing tokenizer.
func NewTokenCounter(mode TokenCounterMode, tokenizerPath string) (TokenCounter, error) {
	switch mode {
	case TokenCounterModeEstimate:
		return NewEstimatingTokenCounter(), nil
	case TokenCounterModeAuto:
		return NewBpeTokenCounter(tokenizerPath), nil
	case TokenCounterModeBPE:
		counter := NewBpeTokenCounter(tokenizerPath)
		if !counter.IsBpeLoaded() {
			return nil, fmt.Errorf("BPE token counter requested but tokenizer could not be loaded from %q", tokenizerPath)
		}
		return counter, nil
	default:
		return nil, fmt.Errorf("unsupported token counter mode %q", mode)
	}
}

func TokenCounterName(counter TokenCounter) string {
	if bpe, ok := counter.(*BpeTokenCounter); ok && bpe.IsBpeLoaded() {
		return "bpe"
	}
	return "estimated"
}
