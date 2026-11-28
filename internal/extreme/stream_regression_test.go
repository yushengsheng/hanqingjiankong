package extreme

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func waitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// Observe the real blocking read, not merely the server-side upgrade.
func waitScannerRead(t *testing.T) { t.Helper(); waitScannerReaders(t, 1) }
func waitScannerReaders(t *testing.T, want int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		b := make([]byte, 1<<20)
		n := runtime.Stack(b, true)
		count := 0
		for _, stack := range strings.Split(string(b[:n]), "\n\n") {
			if strings.Contains(stack, "(*Scanner).runStream") && strings.Contains(stack, "websocket.(*Conn).ReadMessage") {
				count++
			}
		}
		if count >= want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("scanner did not enter blocking ReadMessage")
}

func TestStreamCancelDuringIdleRead(t *testing.T) {
	release := make(chan struct{})
	var releaseOnce sync.Once
	releaseFixture := func() { releaseOnce.Do(func() { close(release) }) }
	serverDone := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(serverDone)
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, []byte(`[]`))
		<-release
	}))
	defer srv.Close()
	defer releaseFixture()
	s := NewScanner(DefaultConfig(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		s.runStream(ctx, "spot", "ws"+strings.TrimPrefix(srv.URL, "http"), func([]byte) error { close(seen); return nil })
	}()
	waitSignal(t, seen, "valid first frame")
	waitScannerRead(t)
	cancel()
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		t.Error("cancellation left real ReadMessage blocked")
	}
	// Always release fixture and await cleanup even when the assertion fails.
	releaseFixture()
	waitSignal(t, done, "stream cleanup")
	waitSignal(t, serverDone, "server cleanup")
	s.mu.RLock()
	connected := s.spotConnected
	s.mu.RUnlock()
	if connected {
		t.Error("stream remains connected after cancellation")
	}
}

func TestStreamCancelDuringHandshake(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(arrived); <-release }))
	defer srv.Close()
	s := NewScanner(DefaultConfig(), nil, nil)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runStream(ctx, "spot", "ws"+strings.TrimPrefix(srv.URL, "http"), func([]byte) error { return nil })
	}()
	waitSignal(t, arrived, "HTTP upgrade request")
	cancel()
	select {
	case <-done:
	case <-time.After(300 * time.Millisecond):
		t.Error("cancellation left HTTP upgrade blocked")
	}
	close(release)
	waitSignal(t, done, "handshake cleanup")
}

func TestStreamIdleTimeoutAndPingPongLiveness(t *testing.T) {
	for _, respond := range []bool{false, true} {
		t.Run(fmt.Sprint(respond), func(t *testing.T) {
			release := make(chan struct{})
			arrived := make(chan struct{})
			peerClosed := make(chan struct{})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer c.Close()
				close(arrived)
				if respond {
					go func() {
						for {
							if _, _, err := c.ReadMessage(); err != nil {
								close(peerClosed)
								return
							}
						}
					}()
				}
				<-release
			}))
			defer srv.Close()
			s := NewScanner(DefaultConfig(), nil, nil)
			s.streamIdleTimeout = 80 * time.Millisecond
			s.streamPingInterval = 20 * time.Millisecond
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan struct{})
			go func() {
				defer close(done)
				s.runStream(ctx, "spot", "ws"+strings.TrimPrefix(srv.URL, "http"), func([]byte) error { return nil })
			}()
			waitSignal(t, arrived, "upgrade")
			waitScannerRead(t)
			time.Sleep(200 * time.Millisecond)
			connected := s.Status().SpotConnected
			if respond && !connected {
				t.Error("healthy ping/pong connection timed out")
			}
			if !respond && connected {
				t.Error("silent peer remained connected past idle deadline")
			}
			cancel()
			waitSignal(t, done, "idle fixture cancellation")
			close(release)
			if respond {
				waitSignal(t, peerClosed, "ping reader cleanup")
			}
		})
	}
}

func TestStreamHandshakeDeadlineWithoutCancellation(t *testing.T) {
	arrived, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(arrived); <-release }))
	defer srv.Close()
	s := NewScanner(DefaultConfig(), nil, nil)
	s.streamHandshakeTimeout = 60 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runStream(ctx, "spot", "ws"+strings.TrimPrefix(srv.URL, "http"), func([]byte) error { return nil })
	}()
	waitSignal(t, arrived, "handshake")
	time.Sleep(150 * time.Millisecond)
	// The raw pending upgrade must have ended rather than waiting on cancellation.
	b := make([]byte, 1<<20)
	n := runtime.Stack(b, true)
	for _, stack := range strings.Split(string(b[:n]), "\n\n") {
		if strings.Contains(stack, "extreme.dialStream(") {
			t.Error("handshake ignored configured bounded deadline")
		}
	}
	cancel()
	close(release)
	waitSignal(t, done, "handshake deadline cleanup")
}

func TestRunDualLoopbackStreamsCancelAfterValidFrames(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	release := make(chan struct{})
	var once sync.Once
	stopFixture := func() { once.Do(func() { close(release) }) }
	defer stopFixture()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.UnixMilli()))
		<-release
	}))
	defer srv.Close()
	s := NewScanner(DefaultConfig(), nil, nil)
	url := "ws" + strings.TrimPrefix(srv.URL, "http")
	s.SetURLs(url, url)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		if err := s.Run(ctx); err != nil {
			t.Errorf("Run failed: %v", err)
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st := s.Status()
		if st.SpotCount == 1 && st.FuturesCount == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if st := s.Status(); st.SpotCount != 1 || st.FuturesCount != 1 {
		cancel()
		stopFixture()
		waitSignal(t, done, "failed fixture cleanup")
		t.Fatal("dual streams did not ingest valid frames")
	}
	waitScannerReaders(t, 2)
	cancel()
	waitSignal(t, done, "Run cancellation with both readers idle")
	if st := s.Status(); st.SpotConnected || st.FuturesConnected || st.SpotCount != 0 || st.FuturesCount != 0 {
		t.Errorf("Run left eligible quotes: %+v", st)
	}
	stopFixture()
}

func TestURLsPreserveExplicitLoopbackOverrides(t *testing.T) {
	s := NewScanner(DefaultConfig(), nil, nil)
	s.SetURLs("ws://127.0.0.1:1111/spot", "ws://127.0.0.1:2222/futures")
	spot, futures := s.URLs()
	if spot != "ws://127.0.0.1:1111/spot" || futures != "ws://127.0.0.1:2222/futures" {
		t.Errorf("URL overrides lost: %q %q", spot, futures)
	}
	s.SetURLs("", "ws://127.0.0.1:3333/futures")
	spot, futures = s.URLs()
	if spot != "ws://127.0.0.1:1111/spot" || futures != "ws://127.0.0.1:3333/futures" {
		t.Errorf("partial URL update changed wrong target: %q %q", spot, futures)
	}
}
