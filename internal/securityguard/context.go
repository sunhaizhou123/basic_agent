package securityguard

import "context"

type originalPromptKey struct{}

func WithOriginalPrompt(ctx context.Context, prompt string) context.Context {
	return context.WithValue(ctx, originalPromptKey{}, prompt)
}

func OriginalPrompt(ctx context.Context) string {
	prompt, _ := ctx.Value(originalPromptKey{}).(string)
	return prompt
}
