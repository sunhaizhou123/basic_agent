package tools

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type webFetchResolverFunc func(context.Context, string) ([]net.IPAddr, error)

func (f webFetchResolverFunc) LookupIPAddr(ctx context.Context, host string) ([]net.IPAddr, error) {
	return f(ctx, host)
}

func TestWebFetchRejectsUnsupportedSchemeAndUserinfo(t *testing.T) {
	t.Parallel()

	resolver := webFetchResolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
		t.Fatal("resolver must not be called for an invalid URL")
		return nil, nil
	})
	cfg := webFetchConfig{resolver: resolver}

	tests := []string{
		"file:///etc/passwd",
		"ftp://example.test/file",
		"example.test/no-scheme",
		"http://user:password@example.test/",
	}
	for _, rawURL := range tests {
		rawURL := rawURL
		t.Run(rawURL, func(t *testing.T) {
			_, err := webFetch(context.Background(), WebFetchParams{URL: rawURL}, cfg)
			if !errors.Is(err, errWebFetchInvalidURL) {
				t.Fatalf("webFetch() error = %v, want %v", err, errWebFetchInvalidURL)
			}
		})
	}
}

func TestWebFetchRejectsPrivateResolvedAddress(t *testing.T) {
	t.Parallel()

	var dialCalls atomic.Int32
	cfg := webFetchConfig{
		resolver: webFetchResolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, nil
		}),
		dialContext: func(context.Context, string, string) (net.Conn, error) {
			dialCalls.Add(1)
			return nil, errors.New("unexpected dial")
		},
	}

	_, err := webFetch(context.Background(), WebFetchParams{URL: "http://private.test/"}, cfg)
	if !errors.Is(err, errWebFetchTargetNotAllowed) {
		t.Fatalf("webFetch() error = %v, want %v", err, errWebFetchTargetNotAllowed)
	}
	if got := dialCalls.Load(); got != 0 {
		t.Fatalf("dial calls = %d, want 0", got)
	}
}

func TestWebFetchRejectsDNSRebindingAtDial(t *testing.T) {
	t.Parallel()

	var lookupCalls atomic.Int32
	var dialCalls atomic.Int32
	cfg := webFetchConfig{
		resolver: webFetchResolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
			if lookupCalls.Add(1) == 1 {
				return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
			}
			return []net.IPAddr{{IP: net.ParseIP("127.0.0.1")}}, nil
		}),
		dialContext: func(context.Context, string, string) (net.Conn, error) {
			dialCalls.Add(1)
			return nil, errors.New("unexpected dial")
		},
	}

	_, err := webFetch(context.Background(), WebFetchParams{URL: "http://rebind.test/"}, cfg)
	if !errors.Is(err, errWebFetchTargetNotAllowed) {
		t.Fatalf("webFetch() error = %v, want %v", err, errWebFetchTargetNotAllowed)
	}
	if got := lookupCalls.Load(); got < 2 {
		t.Fatalf("DNS lookup calls = %d, want at least 2", got)
	}
	if got := dialCalls.Load(); got != 0 {
		t.Fatalf("dial calls = %d, want 0", got)
	}
}

func TestWebFetchRejectsRedirectToPrivateAddress(t *testing.T) {
	t.Parallel()

	var startHits atomic.Int32
	var privateHits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			startHits.Add(1)
			_, port, err := net.SplitHostPort(r.Host)
			if err != nil {
				http.Error(w, "invalid test host", http.StatusInternalServerError)
				return
			}
			http.Redirect(w, r, "http://127.0.0.1:"+port+"/private", http.StatusFound)
		case "/private":
			privateHits.Add(1)
			_, _ = w.Write([]byte("must not be reached"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	serverTarget, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	cfg := testWebFetchConfig(
		webFetchResolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}),
		func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
	)

	_, err = webFetch(
		context.Background(),
		WebFetchParams{URL: "http://public.test:" + serverTarget.Port() + "/start"},
		cfg,
	)
	if !errors.Is(err, errWebFetchTargetNotAllowed) {
		t.Fatalf("webFetch() error = %v, want %v", err, errWebFetchTargetNotAllowed)
	}
	if got := startHits.Load(); got != 1 {
		t.Fatalf("start endpoint hits = %d, want 1", got)
	}
	if got := privateHits.Load(); got != 0 {
		t.Fatalf("private endpoint hits = %d, want 0", got)
	}
}

func TestWebFetchCancellationStopsDial(t *testing.T) {
	t.Parallel()

	dialStarted := make(chan struct{})
	cfg := testWebFetchConfig(
		webFetchResolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}),
		func(ctx context.Context, _, _ string) (net.Conn, error) {
			close(dialStarted)
			<-ctx.Done()
			return nil, ctx.Err()
		},
	)

	ctx, cancel := context.WithCancel(context.Background())
	result := make(chan error, 1)
	go func() {
		_, err := webFetch(ctx, WebFetchParams{URL: "http://cancel.test/"}, cfg)
		result <- err
	}()

	select {
	case <-dialStarted:
		cancel()
	case <-time.After(time.Second):
		cancel()
		t.Fatal("dial did not start")
	}

	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("webFetch() error = %v, want context.Canceled", err)
		}
	case <-time.After(time.Second):
		t.Fatal("webFetch did not stop after cancellation")
	}
}

func TestWebFetchEnforcesResponseSizeLimit(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("123456"))
	}))
	defer server.Close()

	serverTarget, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	cfg := testWebFetchConfig(
		webFetchResolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}),
		func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, server.Listener.Addr().String())
		},
	)
	cfg.maxResponseBytes = 5

	_, err = webFetch(
		context.Background(),
		WebFetchParams{URL: "http://public.test:" + serverTarget.Port() + "/"},
		cfg,
	)
	if !errors.Is(err, errWebFetchResponseTooLarge) {
		t.Fatalf("webFetch() error = %v, want %v", err, errWebFetchResponseTooLarge)
	}
}

func TestWebFetchDoesNotLeakURLOrDialError(t *testing.T) {
	t.Parallel()

	cfg := testWebFetchConfig(
		webFetchResolverFunc(func(context.Context, string) ([]net.IPAddr, error) {
			return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
		}),
		func(context.Context, string, string) (net.Conn, error) {
			return nil, errors.New("dial failed with secret-internal-detail")
		},
	)

	_, err := webFetch(
		context.Background(),
		WebFetchParams{URL: "http://public.test/path?token=secret-query-value"},
		cfg,
	)
	if !errors.Is(err, errWebFetchRequestFailed) {
		t.Fatalf("webFetch() error = %v, want %v", err, errWebFetchRequestFailed)
	}
	if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "public.test") {
		t.Fatalf("webFetch() leaked request details: %q", err)
	}
}

func testWebFetchConfig(resolver webFetchResolver, dial webFetchDialContext) webFetchConfig {
	return webFetchConfig{
		resolver:         resolver,
		dialContext:      dial,
		requestTimeout:   2 * time.Second,
		maxResponseBytes: 1024,
		maxRedirects:     3,
	}
}
