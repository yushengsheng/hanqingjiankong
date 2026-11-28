package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPRefusesRedirectWithoutChangingCallerClient(t *testing.T) {
	var hits atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = w.Write([]byte(`[{"p":"1","T":1792159202123}]`))
	}))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, destination.URL, http.StatusFound) }))
	defer source.Close()
	client := source.Client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error { return nil }
	_, err := NewBinance(source.URL, client).Latest(context.Background(), "BTCUSDT")
	if err == nil || hits.Load() != 0 {
		t.Fatalf("followed redirect: hits=%d err=%v", hits.Load(), err)
	}
	if client.CheckRedirect(nil, nil) != nil {
		t.Fatal("mutated caller client")
	}
}

func TestHTTPAddsFiniteTimeoutWithoutMutatingCaller(t *testing.T) {
	client := &http.Client{}
	p := NewBinance("http://127.0.0.1", client)
	if p.client.Timeout <= 0 || p.client.Timeout > 10*time.Second || client.Timeout != 0 {
		t.Fatal("missing finite isolated timeout")
	}
}

func TestHTTPResponseSizeIsBounded(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`[{"p":"1","T":1792159202123,"ignored":"` + strings.Repeat("x", 2<<20) + `"}]`))
	}))
	defer server.Close()
	_, err := NewBinance(server.URL, server.Client()).Latest(context.Background(), "BTCUSDT")
	if err == nil {
		t.Fatal("accepted oversized response")
	}
}

func TestHTTPContextCancellationPreservedWithoutURLLeak(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	_, err := NewBinance(server.URL, server.Client()).Latest(ctx, "BTCUSDT")
	if !errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), server.URL) {
		t.Fatalf("unsafe/lost cancellation: %v", err)
	}
}

func TestHTTPStatusErrorsAreSafeAndExplainable(t *testing.T) {
	for _, tc := range []struct {
		status int
		want   string
	}{
		{401, "authentication"}, {403, "permission"}, {429, "rate limit"}, {500, "HTTP 500"},
	} {
		t.Run(fmt.Sprint(tc.status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`[{"p":"123","T":1792159202123}]`))
			}))
			defer server.Close()
			_, err := NewBinance(server.URL, server.Client()).Latest(context.Background(), "BTCUSDT")
			if err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), server.URL) || strings.Contains(err.Error(), "123") {
				t.Fatalf("unsafe/unhelpful status error: %v", err)
			}
		})
	}
}
