package app

import (
	"bytes"
	"context"
	"fmt"
	"github.com/gorilla/websocket"
	"marketwatch/internal/store"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStockCLIOnceRunsStreamAndPersistsObservation(t *testing.T) {
	var calls, closed atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		calls.Add(1)
		defer closed.Add(1)
		_ = c.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf(`{"stream":"QQQ@quote","data":{"e":"quote","s":"QQQ","bp":"99.5","ap":"100.5","T":%d}}`, time.Now().UnixMilli())))
		for {
			if _, _, err = c.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer srv.Close()
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	raw := "equity_source: binance_stocks\nrequest_timeout: 300ms\nbinance:\n  stocks_ws_url: ws" + strings.TrimPrefix(srv.URL, "http") + "\nmarkets:\n  alpaca:\n    symbols: [QQQ]\n    strategies: []\nalerts: []\n"
	if err := os.WriteFile(path, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := Run(context.Background(), []string{"--config", path, "--check"}, &out, &errs); code != 0 {
		t.Fatalf("check %d %s", code, errs.String())
	}
	if calls.Load() != 0 {
		t.Fatal("check opened stream")
	}
	out.Reset()
	errs.Reset()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if code := Run(ctx, []string{"--config", path, "--once"}, &out, &errs); code != 0 {
		t.Fatalf("once %d %s %s", code, out.String(), errs.String())
	}
	if calls.Load() != 1 || !strings.Contains(out.String(), `"feed":"binance-stock-midpoint"`) || !strings.Contains(out.String(), `"price":100`) {
		t.Fatalf("once did not wait for stock quote: calls=%d %s", calls.Load(), out.String())
	}
	deadline := time.Now().Add(time.Second)
	for closed.Load() != 1 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if closed.Load() != 1 {
		t.Fatal("once left stream running")
	}
	db, err := store.Open(filepath.Join(dir, "data/market-watch.db.dry-run"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Anchor(context.Background(), "alpaca", "QQQ", "binance-stock-midpoint", time.Now(), time.Minute); err != nil {
		t.Fatalf("stock observation not persisted: %v", err)
	}
}
