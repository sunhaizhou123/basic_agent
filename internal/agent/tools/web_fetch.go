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

// htmlToText 简单的 HTML 转文本
func htmlToText(html string) string {
	// 移除 script 和 style
	s := stripTag(html, "script")
	s = stripTag(s, "style")
	// 移除所有 HTML 标签
	var result strings.Builder
	inTag := false
	for _, r := range s {
		if r == '<' {
			inTag = true
			continue
		}
		if r == '>' {
			inTag = false
			result.WriteString(" ")
			continue
		}
		if !inTag {
			result.WriteRune(r)
		}
	}
	// 清理多余空白
	text := result.String()
	for strings.Contains(text, "  ") {
		text = strings.ReplaceAll(text, "  ", " ")
	}
	for strings.Contains(text, "\n\n\n") {
		text = strings.ReplaceAll(text, "\n\n\n", "\n\n")
	}
	return strings.TrimSpace(text)
}

func stripTag(s, tag string) string {
	lower := strings.ToLower(s)
	tagOpen := "<" + tag
	tagClose := "</" + tag + ">"
	var result strings.Builder
	i := 0
	for i < len(lower) {
		if strings.HasPrefix(lower[i:], tagOpen) {
			end := strings.Index(lower[i:], tagClose)
			if end >= 0 {
				i += end + len(tagClose)
				continue
			}
			break
		}
		result.WriteByte(s[i])
		i++
	}
	if i < len(s) {
		result.WriteString(s[i:])
	}
	return result.String()
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
