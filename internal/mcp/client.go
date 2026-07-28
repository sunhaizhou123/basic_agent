package mcp

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Client MCP 客户端接口（必交付项）
type Client interface {
	// FetchDingtalkContent 获取钉钉文档内容
	FetchDingtalkContent(ctx context.Context, docURL string) (string, error)
	// FetchWPSContent 获取 WPS 文档内容
	FetchWPSContent(ctx context.Context, docURL string) (string, error)
}

// HTTPClient 基于 HTTP 的 MCP 客户端
type HTTPClient struct {
	baseURL    string
	httpClient *http.Client
}

// NewHTTPClient 创建 HTTP MCP 客户端
func NewHTTPClient(baseURL string) *HTTPClient {
	client := &HTTPClient{baseURL: strings.TrimRight(baseURL, "/")}
	client.httpClient = &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= 3 || !sameOrigin(request.URL, via[0].URL) {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	return client
}

// FetchDingtalkContent 获取钉钉文档内容
func (c *HTTPClient) FetchDingtalkContent(ctx context.Context, docURL string) (string, error) {
	if err := validateDocumentURL(docURL, "alidocs.dingtalk.com"); err != nil {
		return "", err
	}
	return c.fetchDoc(ctx, "/mcp/dingtalk", docURL)
}

// FetchWPSContent 获取 WPS 文档内容
func (c *HTTPClient) FetchWPSContent(ctx context.Context, docURL string) (string, error) {
	if err := validateDocumentURL(docURL, "365.kdocs.cn"); err != nil {
		return "", err
	}
	return c.fetchDoc(ctx, "/mcp/wps", docURL)
}

func (c *HTTPClient) fetchDoc(ctx context.Context, path, docURL string) (string, error) {
	endpoint, err := url.Parse(c.baseURL)
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil ||
		(endpoint.Scheme != "http" && endpoint.Scheme != "https") {
		return "", fmt.Errorf("MCP 服务地址配置无效")
	}
	endpoint.Path = strings.TrimRight(endpoint.Path, "/") + path
	query := endpoint.Query()
	query.Set("doc_url", docURL)
	endpoint.RawQuery = query.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return "", fmt.Errorf("创建 MCP 请求失败")
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("MCP 请求失败")
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 5*1024*1024+1))
	if err != nil {
		return "", fmt.Errorf("读取 MCP 响应失败")
	}
	if len(body) > 5*1024*1024 {
		return "", fmt.Errorf("MCP 响应超过大小限制")
	}

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("MCP 服务返回 HTTP %d", resp.StatusCode)
	}

	return string(body), nil
}

func validateDocumentURL(rawURL, allowedHost string) error {
	documentURL, err := url.Parse(rawURL)
	if err != nil || documentURL.Scheme != "https" || documentURL.User != nil || documentURL.Hostname() == "" {
		return fmt.Errorf("文档 URL 无效")
	}
	host := strings.TrimSuffix(strings.ToLower(documentURL.Hostname()), ".")
	allowedHost = strings.ToLower(allowedHost)
	if host != allowedHost && !strings.HasSuffix(host, "."+allowedHost) {
		return fmt.Errorf("文档 URL 域名不受信任")
	}
	return nil
}

func sameOrigin(left, right *url.URL) bool {
	if left == nil || right == nil {
		return false
	}
	return strings.EqualFold(left.Scheme, right.Scheme) && strings.EqualFold(left.Host, right.Host)
}

// InMemoryClient 内存版 MCP 客户端（用于测试）
type InMemoryClient struct{}

// NewInMemoryClient 创建内存版 MCP 客户端
func NewInMemoryClient() *InMemoryClient {
	return &InMemoryClient{}
}

func (c *InMemoryClient) FetchDingtalkContent(_ context.Context, docURL string) (string, error) {
	return fmt.Sprintf("(模拟) 钉钉文档内容: %s", docURL), nil
}

func (c *InMemoryClient) FetchWPSContent(_ context.Context, docURL string) (string, error) {
	return fmt.Sprintf("(模拟) WPS 文档内容: %s", docURL), nil
}
