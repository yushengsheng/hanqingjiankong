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
	cfg, err = config.WithMarkets(cfg, config.MarketsConfig{Binance: config.MarketGroup{Symbols: []string{"BTCUSDT"}}})
	if err != nil {
		t.Fatal(err)
	}
	c := newController(t, cfg, nil)
	c.tick(context.Background(), c.active)
	status := statusMap(t, c)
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

func TestRuntimeMissingCredentialsBlocksStrategyNotConfiguration(t *testing.T) {
	cfg := testConfig(t)
	cfg.Rules[0].Market = "alpaca"
	cfg.Rules[0].Symbol = "QQQ"
	c := newController(t, cfg, map[string]string{cfg.Alpaca.KeyEnv: "", cfg.Alpaca.SecretEnv: ""})
	got := c.active.monitor.Tick(context.Background(), time.Now().UTC())
	if len(got) != 1 || got[0].Status != "credentials_required" {
		t.Fatalf("missing keys should block strategy explicitly: %+v", got)
	}
	stats, err := c.active.db.Stats(context.Background())
	if err != nil || stats["events"] != 0 {
		t.Fatalf("missing keys created events: %v %v", stats, err)
	}
}

func TestWatchQuotesJSONSchema(t *testing.T) {
	b, err := json.Marshal(monitor.Observation{Market: "alpaca", Symbol: "QQQ", Status: "delayed", Price: 100, QuoteTime: time.Now().UTC(), Feed: "yahoo-public"})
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
