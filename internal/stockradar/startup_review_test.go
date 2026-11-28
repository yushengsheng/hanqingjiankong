package stockradar

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"marketwatch/internal/extreme"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
)

func TestRunUsesValidatedCacheWhenInitialDirectoryRefreshFails(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "radar.json")
	anchor := time.Now().Truncate(time.Millisecond).Add(-24*time.Hour - time.Second)
	seed := New(path, nil, nil, nil, nil)
	loadTestCatalog(t, seed, anchor)
	seed.ingest(priceFrame("AAPL", "100", "PRE", anchor.UnixMilli()), anchor)
	if err := seed.saveCache(time.Now()); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(filepath.Join(root, "alerts.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	key := strings.Repeat("a", 64)
	const warning = "Binance Stocks directory request failed"
	var clear, enableAlerts atomic.Bool
	var attempts, sockets atomic.Int32
	directoryStarted := make(chan struct{}, 1)
	reply := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/directory", func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		if r.Header.Get("X-MBX-APIKEY") != key {
			t.Error("directory refresh did not use the saved fixture Key")
		}
		select {
		case directoryStarted <- struct{}{}:
		default:
		}
		select {
		case <-reply:
		case <-r.Context().Done():
			return
		}
		http.Error(w, "fixture outage", http.StatusServiceUnavailable)
	})
	mux.HandleFunc("/price", func(w http.ResponseWriter, r *http.Request) {
		sockets.Add(1)
		if r.Header.Get("X-MBX-APIKEY") != "" {
			t.Error("public price feed received the directory Key")
		}
		u := websocket.Upgrader{}
		c, err := u.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		if c.WriteMessage(websocket.TextMessage, priceFrame("AAPL", "160", "O", time.Now().UnixMilli())) == nil {
			_, _, _ = c.ReadMessage()
		}
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	s := New(path, func() (string, string, error) {
		if clear.Load() {
			return "", "clear", nil
		}
		return key, "saved", nil
	}, func() extreme.Config {
		cfg := extreme.DefaultConfig()
		cfg.NotifyWechat = enableAlerts.Load()
		return cfg
	}, recorderFunc(func(ctx context.Context, e model.Event) error { return db.RecordEvent(ctx, e, false) }), nil)
	s.catalogURL, s.streamURL = server.URL+"/directory", "ws"+strings.TrimPrefix(server.URL, "http")+"/price"
	ctx := startRunFixture(t, s)
	select {
	case <-directoryStarted:
	case <-time.After(time.Second):
		t.Fatal("initial directory refresh did not start")
	}
	for deadline := time.Now().Add(time.Second); ; time.Sleep(5 * time.Millisecond) {
		v := s.Status()
		if v.Connected && v.FreshCount == 1 && len(v.Gainers["24h"]) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("validated cache restored but price socket waited for initial REST response: sockets=%d, status=%+v", sockets.Load(), v)
		}
	}
	close(reply)
	waitFor(t, func() bool { return s.Status().CatalogError == warning })
	if v := s.Status(); v.CatalogAt != formatTime(anchor) || !v.Connected || v.FreshCount != 1 || len(v.Gainers["24h"]) != 1 {
		t.Fatalf("503 discarded or replaced last validated catalog: %+v", v)
	}
	enableAlerts.Store(true)
	waitFor(t, func() bool {
		events, err := db.RecentEvents(ctx, 10)
		return err == nil && len(events) == 1 && events[0].Symbol == "AAPL" && events[0].Window == "24h0m0s" && events[0].Price == 160 && events[0].AnchorPrice == 100
	})
	if attempts.Load() != 1 || sockets.Load() != 1 {
		t.Fatalf("unexpected refresh/reconnect inside retry backoff: REST=%d WS=%d", attempts.Load(), sockets.Load())
	}
	clear.Store(true)
	waitFor(t, func() bool { return !s.Status().Connected && s.Status().CatalogCount == 0 })
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("explicit clear retained private cache: %v", err)
	}
	// With no saved credential even a valid private cache cannot start a feed.
	if err := seed.saveCache(time.Now()); err != nil {
		t.Fatal(err)
	}
	noKey := New(path, func() (string, string, error) { return "", "unset", nil }, nil, nil, nil)
	noKey.catalogURL, noKey.streamURL = s.catalogURL, s.streamURL
	startRunFixture(t, noKey)
	waitFor(t, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
	if v := noKey.Status(); v.Connected || v.CatalogCount != 0 || sockets.Load() != 1 || attempts.Load() != 1 {
		t.Fatalf("started a feed without a saved credential: %+v", v)
	}
}

func TestRunReportsSanitizedBinanceDirectoryAuthErrors(t *testing.T) {
	key := strings.Repeat("a", 64)
	const rejected = "Binance Stocks directory rejected its API key"
	const transient = "Binance Stocks directory request failed"
	for _, tc := range []struct{ name, body, want string }{
		{"key-format", `{"code":-2014,"msg":"` + key + `"}`, rejected},
		{"permissions", `{"code":-2015,"msg":"` + key + `"}`, rejected},
		{"unrelated", `{"code":-1100,"msg":"` + key + `"}`, transient},
		{"oversized", `{"code":-2015,"msg":"` + strings.Repeat("x", 8192) + `"}`, transient},
		{"trailing-garbage", `{"code":-2015}invalid`, transient},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusBadRequest)
				fmt.Fprint(w, tc.body)
			}))
			t.Cleanup(server.Close)
			s := New("", func() (string, string, error) { return key, "saved", nil }, nil, nil, nil)
			s.catalogURL, s.streamURL = server.URL, "ws"+strings.TrimPrefix(server.URL, "http")
			startRunFixture(t, s)
			waitFor(t, func() bool {
				text := s.Status().CatalogError
				return text != "" && text != "Binance Stocks directory refresh pending"
			})
			if got := s.Status().CatalogError; got != tc.want {
				t.Errorf("unsanitized or misclassified catalog_error: got %q, want %q", got, tc.want)
			}
		})
	}
}

func startRunFixture(t *testing.T, s *Scanner) context.Context {
	t.Helper()
	s.settingsInterval = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(time.Second):
			t.Error("fixture scanner did not shut down")
		}
	})
	return ctx
}
