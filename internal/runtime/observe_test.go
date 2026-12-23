package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"marketwatch/internal/config"
	"marketwatch/internal/monitor"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestRuntimeObservationOnlyStatusAndRevisionClear(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/aggTrades" {
			t.Errorf("observation requested history: %s", r.URL.Path)
		}
		fmt.Fprintf(w, `[{"p":"100","T":%d}]`, time.Now().UnixMilli())
	}))
	defer srv.Close()
	cfg := testConfig(t)
	cfg.Binance.BaseURL = srv.URL
	var err error
	cfg, err = config.WithAlerts(cfg, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := newController(t, cfg, nil)
	c.tick(context.Background(), c.active)
	status := statusMap(t, c)
	fields := []string{"running", "dry_run", "poll_interval", "config_revision", "last_tick", "last_results", "watch_quotes", "stats", "recent_events"}
	if len(status) != len(fields) {
		t.Fatalf("watch status returned %d fields, expected %d", len(status), len(fields))
	}
	for _, field := range fields {
		if _, ok := status[field]; !ok {
			t.Errorf("missing status field %s", field)
		}
	}
	raw, ok := status["watch_quotes"].([]any)
	if !ok || len(raw) != 1 {
		t.Fatalf("missing independent observation status: %v", status)
	}
	quote := raw[0].(map[string]any)
	if quote["status"] != "watching" || quote["price"] != float64(100) || len(status["last_results"].([]any)) != 0 {
		t.Fatalf("observation contaminated strategy status: %v", status)
	}
	next, err := config.WithMarkets(cfg, config.MarketsConfig{Binance: config.MarketGroup{Symbols: []string{"ETHUSDT"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(next, nil, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := statusMap(t, c)["watch_quotes"].([]any); len(got) != 0 {
		t.Fatalf("old revision quotes survived: %v", got)
	}
}

func TestWatchQuotesJSONSchema(t *testing.T) {
	b, err := json.Marshal(monitor.Observation{Market: "alpaca", Symbol: "QQQ", Status: "watching", Price: 100, QuoteTime: time.Now().UTC(), Feed: "binance-stock-midpoint"})
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err = json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"market", "symbol", "status", "price", "quote_time", "feed"} {
		if _, ok := v[key]; !ok {
			t.Fatal("missing " + key)
		}
	}
	if _, ok := v["window"]; ok {
		t.Fatal("observation fabricated strategy window")
	}
}
