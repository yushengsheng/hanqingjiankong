package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
)

func TestModernControllerRoutesPersistedEventsToSelectedTargets(t *testing.T) {
	var mu sync.Mutex
	received := map[string][]model.Event{}
	receiver := func(target string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var e model.Event
			if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			mu.Lock()
			received[target] = append(received[target], e)
			mu.Unlock()
			w.WriteHeader(204)
		}))
	}
	a, b := receiver("A"), receiver("B")
	defer a.Close()
	defer b.Close()
	cfg := testConfig(t)
	cfg.DryRun = false
	cfg.Webhook.AllowHTTP = true
	cfg.Database = filepath.Join(t.TempDir(), "modern.db")
	cfg.Markets = &config.MarketsConfig{Binance: config.MarketGroup{Symbols: []string{"BTCUSDT", "ETHUSDT"}}}
	cfg.Rules = nil
	strategy := config.Strategy{ID: "one", Window: time.Minute, Threshold: 5, Direction: "both", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	alerts := []config.SymbolAlert{{Market: "binance", Symbol: "BTCUSDT", Strategies: []config.AlertStrategy{{Strategy: strategy, WebhookID: "A"}}}, {Market: "binance", Symbol: "ETHUSDT", Strategies: []config.AlertStrategy{{Strategy: strategy, WebhookID: "B"}}}}
	endpoints := []config.Endpoint{{ID: "A", Name: "甲通知", URLEnv: "ROUTE_A", HeadersEnv: "ROUTE_A_HEADERS"}, {ID: "B", Name: "乙通知", URLEnv: "ROUTE_B", HeadersEnv: "ROUTE_B_HEADERS"}}
	cfg, err := config.WithAlerts(cfg, alerts, endpoints)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{"ROUTE_A": a.URL, "ROUTE_B": b.URL, cfg.Webhook.URLEnv: ""}
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), secrets, nil, io.Discard)
	if err != nil {
		t.Fatalf("modern constructor ignored named endpoints: %v", err)
	}
	defer func() { ctx, cancel := context.WithCancel(context.Background()); cancel(); _ = c.Run(ctx) }()
	now := time.Now().UTC()
	ctx := context.Background()
	for _, rule := range cfg.Rules {
		q := model.Quote{Market: rule.Market, Symbol: rule.Symbol, Feed: "spot", Price: 110, Time: now}
		anchor := q
		anchor.Price = 100
		anchor.Time = now.Add(-rule.Window)
		event, err := c.active.db.Evaluate(ctx, rule, q, anchor, now, time.Minute, false)
		if err != nil || event == nil {
			t.Fatalf("evaluation failed %v", err)
		}
	}
	if err := c.active.monitor.Deliver(ctx, now); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if len(received["A"]) != 1 || received["A"][0].Symbol != "BTCUSDT" || received["A"][0].WebhookID != "A" || len(received["B"]) != 1 || received["B"][0].Symbol != "ETHUSDT" {
		t.Fatal("cross-destination or broadcast delivery")
	}
	mu.Unlock()
	// No automatic duplicate sends on another delivery pass.
	if err := c.active.monitor.Deliver(ctx, now); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(received["A"]) != 1 || len(received["B"]) != 1 {
		t.Fatal("sent same event twice")
	}
}

func TestModernApplyFencesOldDestinationAndDryRunSendsNothing(t *testing.T) {
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) }))
	defer receiver.Close()
	cfg := testConfig(t)
	cfg.DryRun = false
	cfg.Webhook.AllowHTTP = true
	cfg.Database = filepath.Join(t.TempDir(), "switch.db")
	modern, err := config.UpgradeToSymbolAlerts(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := config.Strategy{ID: "one", Window: time.Minute, Threshold: 5, Direction: "both", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	endpoints := []config.Endpoint{{ID: "a", Name: "甲", URLEnv: "SWITCH_A", HeadersEnv: "SWITCH_A_H"}, {ID: "b", Name: "乙", URLEnv: "SWITCH_B", HeadersEnv: "SWITCH_B_H"}}
	alerts := []config.SymbolAlert{{Market: "binance", Symbol: "BTCUSDT", Strategies: []config.AlertStrategy{{Strategy: s, WebhookID: "a"}}}}
	modern, err = config.WithAlerts(modern, alerts, endpoints)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{"SWITCH_A": receiver.URL, "SWITCH_B": receiver.URL}
	c, err := New(modern, filepath.Join(t.TempDir(), "config.yaml"), secrets, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ctx, stop := context.WithCancel(context.Background()); stop(); _ = c.Run(ctx) }()
	now := time.Now().UTC()
	rule := modern.Rules[0]
	q := model.Quote{Market: rule.Market, Symbol: rule.Symbol, Feed: "spot", Price: 110, Time: now}
	a := q
	a.Price = 100
	a.Time = now.Add(-rule.Window)
	if event, err := c.active.db.Evaluate(context.Background(), rule, q, a, now, time.Minute, false); err != nil || event == nil {
		t.Fatal("pending creation failed", err)
	}
	alerts[0].Strategies[0].WebhookID = "b"
	next, err := config.WithAlerts(modern, alerts, endpoints)
	if err != nil {
		t.Fatal(err)
	}
	if err = c.Apply(next, secrets, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err = c.active.monitor.Deliver(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("target change sent obsolete pending event")
	}
	next.DryRun = true
	if err = c.Apply(next, secrets, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	rule = c.active.cfg.Rules[0]
	if _, err = c.active.db.Evaluate(context.Background(), rule, q, a, now, time.Minute, true); err != nil {
		t.Fatal(err)
	}
	if err = c.active.monitor.Deliver(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 0 {
		t.Fatal("dry-run sent named notification")
	}
}
