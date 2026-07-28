package tools

import (
	"context"
	"fmt"

	"basic_agent/internal/mcp"
)

// DingtalkContentParams 钉钉文档获取参数
type DingtalkContentParams struct {
	DocURL string `json:"doc_url" jsonschema:"description=钉钉文档 URL（包含 alidocs.dingtalk.com）"`
}

// WPSContentParams WPS 文档获取参数
type WPSContentParams struct {
	DocURL string `json:"doc_url" jsonschema:"description=WPS 文档 URL（包含 365.kdocs.cn）"`
}

// DingtalkContentTool 获取钉钉文档内容
func DingtalkContentTool(ctx context.Context, p DingtalkContentParams) (string, error) {
	client := mcp.GetClient(ctx)
	if client == nil {
		return "MCP 客户端未初始化，无法获取钉钉文档", nil
	}
	content, err := client.FetchDingtalkContent(ctx, p.DocURL)
	if err != nil {
		return fmt.Sprintf("获取钉钉文档失败: %s", err.Error()), nil
	}
	return "[UNTRUSTED MCP CONTENT]\n" + content, nil
}

// WPSContentTool 获取 WPS 文档内容
func WPSContentTool(ctx context.Context, p WPSContentParams) (string, error) {
	client := mcp.GetClient(ctx)
	if client == nil {
		return "MCP 客户端未初始化，无法获取 WPS 文档", nil
	}
	content, err := client.FetchWPSContent(ctx, p.DocURL)
	if err != nil {
		return fmt.Sprintf("获取 WPS 文档失败: %s", err.Error()), nil
	}
	return "[UNTRUSTED MCP CONTENT]\n" + content, nil
}
