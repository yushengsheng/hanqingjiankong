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

func TestRunPriceToSQLite(t *testing.T) {
	root := t.TempDir()
	// Optional isolated export exercises Telegram on this exact event.
	if dir := os.Getenv("MW_TEST_STOCK_EXPORT_DIR"); dir != "" {
		var err error
		root, err = os.MkdirTemp(dir, "stock-chain-")
		if err != nil {
			t.Fatal(err)
		}
	}
	db, err := store.Open(filepath.Join(root, "stock-events.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var scanner atomic.Pointer[Scanner]
	mux := http.NewServeMux()
	mux.HandleFunc("/directory", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"symbols":[{"symbol":"BRK/B"},{"symbol":"SPY"},{"symbol":"AAPL"}]}`)
	})
	mux.HandleFunc("/price", func(w http.ResponseWriter, r *http.Request) {
		u := websocket.Upgrader{}
		c, err := u.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		// This fixture tests newly refreshed membership (including SPY), not
		// early cache-only startup. Frames sent before that membership is
		// installed must be ignored, so wait for the actual directory readback.
		deadline := time.Now().Add(time.Second)
		for scanner.Load().List("", 0, 1).Total != 3 {
			if time.Now().After(deadline) {
				return
			}
			time.Sleep(time.Millisecond)
		}
		now := time.Now().UnixMilli()
		for _, raw := range [][]byte{priceFrame("SPY", "400", "ON", now-900000), priceFrame("BRK/B", "130", "POST", now)} {
			if c.WriteMessage(websocket.TextMessage, raw) != nil {
				return
			}
		}
		_, _, _ = c.ReadMessage()
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	now := time.Now().Truncate(time.Millisecond)
	path := filepath.Join(root, "fixture-cache.json")
	seed := New(path, nil, nil, nil, nil)
	start := now.Add(-24*time.Hour - time.Second)
	if err := seed.replaceCatalog([]byte(`{"symbols":[{"symbol":"BRK/B"}]}`), start); err != nil {
		t.Fatal(err)
	}
	seed.setConnected(true)
	seed.ingest(priceFrame("BRK/B", "80", "PRE", start.UnixMilli()), start)
	if err := seed.saveCache(now); err != nil {
		t.Fatal(err)
	}
	key := func() (string, string, error) { return strings.Repeat("a", 64), "fixture", nil }
	s := New(path, key, extreme.DefaultConfig, recorderFunc(func(ctx context.Context, e model.Event) error { return db.RecordEvent(ctx, e, false) }), nil)
	s.catalogURL, s.streamURL = srv.URL+"/directory", "ws"+strings.TrimPrefix(srv.URL, "http")+"/price"
	s.settingsInterval = 10 * time.Millisecond
	scanner.Store(s)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(4 * time.Second):
			t.Error("fixture scanner did not stop")
		}
	}()
	waitFor(t, func() bool {
		v := s.Status()
		return v.CatalogCount == 3 && v.FreshCount == 1 && v.HistoricalCount == 1 && v.UnavailableCount == 1 && len(v.Gainers["24h"]) == 1
	})
	waitFor(t, func() bool {
		events, err := db.RecentEvents(ctx, 10)
		return err == nil && len(events) == 1 && events[0].Symbol == "BRK/B" && events[0].Window == "24h0m0s" && events[0].Price == 130 && events[0].AnchorPrice == 80
	})
	if jobs, err := db.Due(ctx, time.Now(), 10); err != nil || len(jobs) != 0 {
		t.Fatalf("stock extreme created webhook work or read failed: %v %v", jobs, err)
	}
}
