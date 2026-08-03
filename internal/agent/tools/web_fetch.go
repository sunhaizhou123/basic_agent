package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
)

const (
	webFetchRequestTimeout   = 20 * time.Second
	webFetchDialTimeout      = 5 * time.Second
	webFetchResponseMaxBytes = int64(10 * 1024 * 1024)
	webFetchMaxRedirects     = 5
)

var (
	errWebFetchInvalidURL       = errors.New("web fetch: invalid URL")
	errWebFetchTargetNotAllowed = errors.New("web fetch: target is not allowed")
	errWebFetchDNSLookup        = errors.New("web fetch: DNS lookup failed")
	errWebFetchRequestFailed    = errors.New("web fetch: request failed")
	errWebFetchResponseTooLarge = errors.New("web fetch: response exceeds size limit")
)

type webFetchResolver interface {
	LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error)
}

type webFetchDialContext func(ctx context.Context, network, address string) (net.Conn, error)

type webFetchConfig struct {
	resolver         webFetchResolver
	dialContext      webFetchDialContext
	requestTimeout   time.Duration
	maxResponseBytes int64
	maxRedirects     int
}

// WebFetchParams 网页获取参数
type WebFetchParams struct {
	URL    string `json:"url" jsonschema:"description=要获取的 URL"`
	Prompt string `json:"prompt,omitempty" jsonschema:"description=对页面内容执行的提示"`
}

// WebFetchTool 获取 URL 内容并转为文本
func WebFetchTool(ctx context.Context, p WebFetchParams) (string, error) {
	dialer := &net.Dialer{
		Timeout:   webFetchDialTimeout,
		KeepAlive: 30 * time.Second,
	}
	return webFetch(ctx, p, webFetchConfig{
		resolver:         net.DefaultResolver,
		dialContext:      dialer.DialContext,
		requestTimeout:   webFetchRequestTimeout,
		maxResponseBytes: webFetchResponseMaxBytes,
		maxRedirects:     webFetchMaxRedirects,
	})
}

func webFetch(ctx context.Context, p WebFetchParams, cfg webFetchConfig) (string, error) {
	cfg = normalizeWebFetchConfig(cfg)

	target, err := url.Parse(p.URL)
	if err != nil {
		return "", errWebFetchInvalidURL
	}
	if err := validateWebFetchURL(ctx, target, cfg.resolver); err != nil {
		return "", err
	}

	requestCtx, cancel := context.WithTimeout(ctx, cfg.requestTimeout)
	defer cancel()

	transport := &http.Transport{
		Proxy:                 nil,
		DialContext:           secureWebFetchDialer(cfg.resolver, cfg.dialContext),
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          2,
		MaxIdleConnsPerHost:   1,
		IdleConnTimeout:       10 * time.Second,
		TLSHandshakeTimeout:   webFetchDialTimeout,
		ResponseHeaderTimeout: 10 * time.Second,
		ExpectContinueTimeout: time.Second,
	}
	defer transport.CloseIdleConnections()

	client := &http.Client{
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > cfg.maxRedirects {
				return errors.New("web fetch: too many redirects")
			}
			return validateWebFetchURL(req.Context(), req.URL, cfg.resolver)
		},
	}

	req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", errWebFetchInvalidURL
	}
	req.Header.Set("User-Agent", "basic-agent-web-fetch/1.0")
	req.Header.Set("Accept", "text/html,text/plain,application/json;q=0.9,*/*;q=0.5")

	resp, err := client.Do(req)
	if err != nil {
		return "", sanitizeWebFetchRequestError(requestCtx, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Sprintf("HTTP 状态码: %d", resp.StatusCode), nil
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, cfg.maxResponseBytes+1))
	if err != nil {
		if requestCtx.Err() != nil {
			return "", requestCtx.Err()
		}
		return "", errors.New("web fetch: failed to read response")
	}
	if int64(len(body)) > cfg.maxResponseBytes {
		return "", errWebFetchResponseTooLarge
	}

	content := string(body)

	// 简单的 HTML 转文本（去除标签）
	if isHTML(content) {
		content = htmlToText(content)
	}

	// 如果有 prompt，在内容前加上提示
	if p.Prompt != "" {
		content = fmt.Sprintf("页面内容:\n%s\n\n用户问题: %s", content, p.Prompt)
	}

	// 限制输出长度
	if len(content) > 50000 {
		content = content[:50000] + "\n... (内容过长，已截断)"
	}

	return content, nil
}

func normalizeWebFetchConfig(cfg webFetchConfig) webFetchConfig {
	if cfg.resolver == nil {
		cfg.resolver = net.DefaultResolver
	}
	if cfg.dialContext == nil {
		dialer := &net.Dialer{Timeout: webFetchDialTimeout, KeepAlive: 30 * time.Second}
		cfg.dialContext = dialer.DialContext
	}
	if cfg.requestTimeout <= 0 {
		cfg.requestTimeout = webFetchRequestTimeout
	}
	if cfg.maxResponseBytes <= 0 {
		cfg.maxResponseBytes = webFetchResponseMaxBytes
	}
	if cfg.maxRedirects <= 0 {
		cfg.maxRedirects = webFetchMaxRedirects
	}
	return cfg
}

func validateWebFetchURL(ctx context.Context, target *url.URL, resolver webFetchResolver) error {
	if target == nil || !target.IsAbs() || target.Opaque != "" {
		return errWebFetchInvalidURL
	}
	if target.Scheme != "http" && target.Scheme != "https" {
		return errWebFetchInvalidURL
	}
	if target.User != nil || target.Hostname() == "" {
		return errWebFetchInvalidURL
	}
	if _, err := webFetchPort(target); err != nil {
		return errWebFetchInvalidURL
	}

	host := strings.TrimSuffix(strings.ToLower(target.Hostname()), ".")
	if isMetadataHostname(host) {
		return errWebFetchTargetNotAllowed
	}

	addresses, err := resolveWebFetchHost(ctx, resolver, host)
	if err != nil {
		return err
	}
	for _, address := range addresses {
		if isForbiddenWebFetchAddress(address) {
			return errWebFetchTargetNotAllowed
		}
	}
	return nil
}

func resolveWebFetchHost(ctx context.Context, resolver webFetchResolver, host string) ([]netip.Addr, error) {
	if literal, err := netip.ParseAddr(host); err == nil {
		return []netip.Addr{literal.Unmap()}, nil
	}

	resolved, err := resolver.LookupIPAddr(ctx, host)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, errWebFetchDNSLookup
	}
	if len(resolved) == 0 {
		return nil, errWebFetchDNSLookup
	}

	addresses := make([]netip.Addr, 0, len(resolved))
	for _, resolvedAddress := range resolved {
		address, ok := netip.AddrFromSlice(resolvedAddress.IP)
		if !ok {
			return nil, errWebFetchDNSLookup
		}
		if resolvedAddress.Zone != "" {
			address = address.WithZone(resolvedAddress.Zone)
		}
		addresses = append(addresses, address.Unmap())
	}
	return addresses, nil
}

func isForbiddenWebFetchAddress(address netip.Addr) bool {
	address = address.Unmap()
	if !address.IsValid() || address.Zone() != "" {
		return true
	}
	if address.IsUnspecified() ||
		address.IsLoopback() ||
		address.IsPrivate() ||
		address.IsLinkLocalUnicast() ||
		address.IsLinkLocalMulticast() ||
		address.IsMulticast() ||
		!address.IsGlobalUnicast() {
		return true
	}

	// Some cloud metadata endpoints live outside ranges classified as private
	// by the standard library.
	switch address.String() {
	case "100.100.100.200", // Alibaba Cloud
		"168.63.129.16",   // Azure platform virtual IP
		"169.254.169.254", // AWS, GCP, Azure and others
		"169.254.170.2",   // AWS ECS task metadata
		"169.254.170.23",  // AWS EKS Pod Identity
		"fd00:ec2::254":   // AWS IPv6 metadata endpoint
		return true
	default:
		return false
	}
}

func isMetadataHostname(host string) bool {
	switch host {
	case "metadata.google.internal",
		"metadata.goog",
		"instance-data",
		"instance-data.ec2.internal":
		return true
	default:
		return false
	}
}

func webFetchPort(target *url.URL) (string, error) {
	port := target.Port()
	if port == "" {
		switch target.Scheme {
		case "http":
			return "80", nil
		case "https":
			return "443", nil
		default:
			return "", errWebFetchInvalidURL
		}
	}

	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return "", errWebFetchInvalidURL
	}
	return port, nil
}

func secureWebFetchDialer(resolver webFetchResolver, dial webFetchDialContext) webFetchDialContext {
	return func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" && network != "tcp4" && network != "tcp6" {
			return nil, errWebFetchRequestFailed
		}

		host, port, err := net.SplitHostPort(address)
		if err != nil {
			return nil, errWebFetchRequestFailed
		}
		addresses, err := resolveWebFetchHost(ctx, resolver, strings.TrimSuffix(strings.ToLower(host), "."))
		if err != nil {
			return nil, err
		}
		for _, resolvedAddress := range addresses {
			if isForbiddenWebFetchAddress(resolvedAddress) {
				return nil, errWebFetchTargetNotAllowed
			}
		}

		for _, resolvedAddress := range addresses {
			conn, dialErr := dial(ctx, network, net.JoinHostPort(resolvedAddress.String(), port))
			if dialErr == nil {
				return conn, nil
			}
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		return nil, errWebFetchRequestFailed
	}
}

func sanitizeWebFetchRequestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case errors.Is(err, errWebFetchInvalidURL):
		return errWebFetchInvalidURL
	case errors.Is(err, errWebFetchTargetNotAllowed):
		return errWebFetchTargetNotAllowed
	case errors.Is(err, errWebFetchDNSLookup):
		return errWebFetchDNSLookup
	default:
		return errWebFetchRequestFailed
	}
}

// isHTML 检查内容是否为 HTML
func isHTML(s string) bool {
	return strings.Contains(strings.ToLower(s[:min(500, len(s))]), "<html") ||
		strings.Contains(strings.ToLower(s[:min(500, len(s))]), "<!doctype")
}

// htmlToText 使用 HTML 解析器将 HTML 转换为可读文本
func htmlToText(raw string) string {
	doc, err := html.Parse(strings.NewReader(raw))
	if err != nil {
		// 解析失败时返回原始文本
		return raw
	}

	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			text := strings.TrimSpace(n.Data)
			if text != "" {
				if b.Len() > 0 && !endsWithNewline(&b) {
					b.WriteByte(' ')
				}
				b.WriteString(text)
			}
			return
		}

		if n.Type != html.ElementNode {
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				walk(c)
			}
			return
		}

		tag := n.Data

		// 跳过这些元素及其子树
		switch tag {
		case "script", "style", "head", "noscript":
			return
		}

		// 块级元素前换行
		if isBlockElement(tag) {
			b.WriteByte('\n')
		}

		// 处理 <a> 标签：输出 [text](href)
		if tag == "a" {
			href := getAttr(n, "href")
			var inner strings.Builder
			for c := n.FirstChild; c != nil; c = c.NextSibling {
				collectText(c, &inner)
			}
			text := strings.TrimSpace(inner.String())
			if text != "" && href != "" {
				b.WriteString(fmt.Sprintf("[%s](%s)", text, href))
			} else if text != "" {
				b.WriteString(text)
			}
			return
		}

		// 处理 <img> 标签：输出 [alt]
		if tag == "img" {
			alt := getAttr(n, "alt")
			if alt != "" {
				b.WriteString(fmt.Sprintf("[%s]", alt))
			}
			return
		}

		// <br> 输出换行
		if tag == "br" {
			b.WriteByte('\n')
			return
		}

		// <hr> 输出分隔线
		if tag == "hr" {
			b.WriteString("\n---\n")
			return
		}

		// 递归处理子节点
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}

		// 块级元素后换行
		if isBlockElement(tag) {
			b.WriteByte('\n')
		}
	}

	walk(doc)

	text := b.String()

	// 折叠连续空行
	for strings.Contains(text, "\n\n\n") {
		text = strings.ReplaceAll(text, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(text)
}

// isBlockElement 判断 HTML 标签是否为块级元素
func isBlockElement(tag string) bool {
	switch tag {
	case "p", "div", "section", "article", "header", "footer", "nav", "main",
		"h1", "h2", "h3", "h4", "h5", "h6",
		"li", "ul", "ol", "table", "tr", "td", "th",
		"blockquote", "pre", "figure", "figcaption",
		"dl", "dt", "dd", "form", "fieldset":
		return true
	}
	return false
}

// getAttr 获取节点的指定属性值
func getAttr(n *html.Node, key string) string {
	for _, attr := range n.Attr {
		if attr.Key == key {
			return attr.Val
		}
	}
	return ""
}

// collectText 递归收集节点内所有文本
func collectText(n *html.Node, b *strings.Builder) {
	if n.Type == html.TextNode {
		b.WriteString(n.Data)
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		collectText(c, b)
	}
}

// endsWithNewline 检查 Builder 是否以换行结尾
func endsWithNewline(b *strings.Builder) bool {
	s := b.String()
	return len(s) == 0 || s[len(s)-1] == '\n'
}
