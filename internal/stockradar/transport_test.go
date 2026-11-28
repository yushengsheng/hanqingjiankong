package stockradar

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestCatalogRejectsRedirectWithoutLeakingKey(t *testing.T) {
	var followed atomic.Bool
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer first.Close()
	if _, err := fetchCatalog(context.Background(), first.URL, "fixture-key"); err == nil || followed.Load() || strings.Contains(err.Error(), "fixture-key") {
		t.Fatalf("unsafe catalog redirect: %v", err)
	}
}

func TestCatalogHonorsBinanceRetryAfterWithoutEchoingResponse(t *testing.T) {
	for _, tc := range []struct {
		code   int
		header string
		delay  time.Duration
	}{
		{http.StatusTooManyRequests, "600", 10 * time.Minute},
		{http.StatusTeapot, "259200", 72 * time.Hour},
		{http.StatusTeapot, "", 72 * time.Hour},
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", tc.header)
			w.WriteHeader(tc.code)
			io.WriteString(w, "untrusted-body")
		}))
		_, err := fetchCatalog(context.Background(), server.URL, "fixture-key")
		server.Close()
		var rate *catalogRateLimit
		if !errors.As(err, &rate) || rate.delay != tc.delay || strings.Contains(err.Error(), "untrusted-body") {
			t.Fatalf("rate limit did not safely declare backoff: %v", err)
		}
	}
}

func TestCancelClosesStalledStreamHandshake(t *testing.T) {
	arrived := make(chan struct{})
	peerClosed := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			peerClosed <- err
			return
		}
		defer conn.Close()
		close(arrived)
		_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
		_, err = rw.ReadByte()
		peerClosed <- err
	}))
	defer server.Close()
	s := New("", nil, nil, nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); s.readStream(ctx, "ws"+strings.TrimPrefix(server.URL, "http")) }()
	select {
	case <-arrived:
	case <-time.After(time.Second):
		t.Fatal("stalled handshake was never reached")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("blocked websocket upgrade did not cancel")
	}
	select {
	case err := <-peerClosed:
		if err != io.EOF {
			t.Fatalf("peer not closed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("peer remained open")
	}
}
