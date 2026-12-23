package runtime

import (
	"context"
	"fmt"
	"github.com/gorilla/websocket"
	"marketwatch/internal/config"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildFeedsStocksSingleRunner(t *testing.T) {
	cfg, err := config.Parse([]byte("equity_source: binance_stocks\nmarkets:\n  alpaca:\n    symbols: [QQQ]\nalerts: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	feeds := BuildFeeds(cfg, &http.Client{})
	if fmt.Sprintf("%T", feeds["alpaca"]) != "*provider.BinanceStocks" || len(RunnableFeeds(feeds)) != 1 {
		t.Fatalf("wrong source %T or duplicate runner", feeds["alpaca"])
	}
}

func TestStocksControllerLifecycleStopsBeforeApplyCommit(t *testing.T) {
	var connects, active, maxActive atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		connects.Add(1)
		n := active.Add(1)
		defer active.Add(-1)
		for {
			old := maxActive.Load()
			if n <= old || maxActive.CompareAndSwap(old, n) {
				break
			}
		}
		_ = c.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf(`{"stream":"QQQ@quote","data":{"e":"quote","s":"QQQ","bp":"99","ap":"101","T":%d}}`, time.Now().UnixMilli())))
		for {
			if _, _, err = c.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	cfg, err := config.Parse([]byte("equity_source: binance_stocks\nrequest_timeout: 1s\nmarkets:\n  alpaca:\n    symbols: [QQQ]\nalerts: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Database = filepath.Join(t.TempDir(), "stock.db")
	cfg.Binance.StocksWSURL = "ws" + strings.TrimPrefix(srv.URL, "http")
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if connects.Load() != 0 {
		t.Fatal("New opened network")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("stream leaked on stop")
		}
	}()
	waitFor(t, func() bool { return connects.Load() == 1 })
	waitFor(t, func() bool { return len(statusMap(t, c)["watch_quotes"].([]any)) == 1 })
	// Exercise an actual ordinary configuration change; identical saves no
	// longer replace the generation or close its stock quote subscription.
	cfg.PollInterval += time.Second
	if err := c.Apply(cfg, nil, func() error {
		// Peer observes socket close asynchronously; require it before releasing commit.
		deadline := time.Now().Add(time.Second)
		for active.Load() != 0 && time.Now().Before(deadline) {
			time.Sleep(time.Millisecond)
		}
		if active.Load() != 0 {
			t.Error("old stream alive at commit")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return connects.Load() == 2 })
	if maxActive.Load() > 1 {
		t.Fatal("generations overlapped stock connections")
	}
}
