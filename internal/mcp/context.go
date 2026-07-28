package mcp

import (
	"context"
)

type contextKey string

const clientKey contextKey = "mcp_client"

// WithClient 将 MCP 客户端注入到 context
func WithClient(ctx context.Context, client Client) context.Context {
	return context.WithValue(ctx, clientKey, client)
}

// GetClient 从 context 获取 MCP 客户端
func GetClient(ctx context.Context) Client {
	if c, ok := ctx.Value(clientKey).(Client); ok {
		return c
	}
	return nil
}
