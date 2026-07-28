package mcp

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestHTTPClientRejectsLookalikeDocumentHost(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		requests.Add(1)
	}))
	defer server.Close()

	client := NewHTTPClient(server.URL)
	_, err := client.FetchWPSContent(context.Background(), "https://evil.example/?next=365.kdocs.cn")
	if err == nil || !strings.Contains(err.Error(), "不受信任") {
		t.Fatalf("lookalike host error = %v", err)
	}
	if requests.Load() != 0 {
		t.Fatal("untrusted document URL reached the MCP server")
	}
}

func TestHTTPClientEncodesDocumentURLAndReadsBoundedResponse(t *testing.T) {
	documentURL := "https://365.kdocs.cn/l/example?x=1&y=two"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("doc_url"); got != documentURL {
			t.Fatalf("doc_url query = %q, want %q", got, documentURL)
		}
		_, _ = w.Write([]byte("document body"))
	}))
	defer server.Close()

	content, err := NewHTTPClient(server.URL).FetchWPSContent(context.Background(), documentURL)
	if err != nil || content != "document body" {
		t.Fatalf("content = %q, err=%v", content, err)
	}
}

func TestHTTPClientDoesNotFollowCrossOriginRedirect(t *testing.T) {
	var redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Add(1)
	}))
	defer target.Close()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusFound)
	}))
	defer source.Close()

	_, err := NewHTTPClient(source.URL).FetchWPSContent(context.Background(), "https://365.kdocs.cn/l/example")
	if err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("cross-origin redirect error = %v", err)
	}
	if redirected.Load() != 0 {
		t.Fatal("cross-origin redirect was followed")
	}
}
