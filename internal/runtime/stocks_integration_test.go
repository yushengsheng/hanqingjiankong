package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/monitor"
	"marketwatch/internal/store"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestStockPersistentWindowsAndLocalNotification(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf(`{"stream":"QQQ@quote","data":{"e":"quote","s":"QQQ","bp":"109.5","ap":"110.5","T":%d}}`, now.UnixMilli())))
		for {
			if _, _, err = c.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer feed.Close()
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event model.Event
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Error(err)
		}
		if event.Feed != "binance-stock-midpoint" || event.WebhookID != "desk" || event.Price != 110 || event.AnchorPrice != 100 {
			t.Errorf("wrong event %+v", event)
		}
		calls.Add(1)
		w.WriteHeader(204)
	}))
	defer receiver.Close()
	cfg, err := config.Parse([]byte("equity_source: binance_stocks\ndry_run: false\nwebhook:\n  allow_http: true\nmarkets:\n  alpaca:\n    symbols: [QQQ]\n    strategies: []\nendpoints: [{id: desk, name: Desk, url_env: DESK_URL, headers_env: DESK_HEADERS}]\nalerts:\n  - market: alpaca\n    symbol: QQQ\n    strategies:\n      - {id: hour, window: 1h, threshold_percent: 5, direction: up, webhook_id: desk}\n      - {id: day, window: 1d, threshold_percent: 5, direction: up, webhook_id: desk}\n      - {id: week, window: 7d, threshold_percent: 5, direction: up, webhook_id: desk}\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Binance.StocksWSURL = "ws" + strings.TrimPrefix(feed.URL, "http")
	alerts, observations := BuildFeeds(cfg, &http.Client{}, func(string) string { t.Error("stock feed requested credentials"); return "" })
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- RunnableFeeds(alerts, observations)[0].Run(ctx) }()
	defer func() { cancel(); <-done }()
	sender, err := PrepareNamedSender(cfg, func(name string) string {
		if name == "DESK_URL" {
			return receiver.URL
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "stock.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	// Preload real same-feed fixture observations, then reopen SQLite to prove persistence.
	history := []model.Quote{}
	for _, r := range cfg.Rules {
		history = append(history, model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Price: 100, Bid: 99.5, Ask: 100.5, Time: now.Add(-r.Window)})
	}
	if err = db.PutQuotes(ctx, history); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := monitor.New(monitor.Options{Store: db, Rules: cfg.Rules, Feeds: alerts, Watchlist: ConfigWatchlist(cfg), ObservationFeeds: observations, Sender: sender, TTL: time.Minute, HistoryRetention: cfg.HistoryRetention, RequestTimeout: time.Second, RetryInterval: time.Second, MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	got := m.Tick(ctx, now)
	if len(got) != 3 {
		t.Fatalf("%+v", got)
	}
	for _, r := range got {
		if r.Status != "triggered" || r.AnchorPrice != 100 {
			t.Fatalf("window: %+v", r)
		}
	}
	if err = m.Deliver(ctx, now); err != nil {
		t.Fatal(err)
	}
	if err = m.Deliver(ctx, now); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 3 {
		t.Fatalf("wrong local deliveries %d", calls.Load())
	}
	stats, err := db.Stats(ctx)
	if err != nil || stats["events"] != 3 || stats["outbox"] != 3 {
		t.Fatalf("stats=%v %v", stats, err)
	}
	jobs, err := db.Due(ctx, now, 20)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("accepted jobs still pending: %+v %v", jobs, err)
	}
}
