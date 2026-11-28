package runtime

import (
	"context"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
)

func TestIndependentExtremeIdentityRequiresExactShape(t *testing.T) {
	_, cfg, secrets := reviewController(t, "ordinary")
	valid := model.Event{RuleID: "extreme-binance-BTCUSDT-24h", Market: "binance", Symbol: "BTCUSDT", Window: "24h0m0s"}
	cases := []struct {
		name string
		edit func(*model.Event)
	}{
		{"prefix_only", func(e *model.Event) { e.RuleID = "extreme-user" }},
		{"market_mismatch", func(e *model.Event) { e.Market = "binance_futures" }},
		{"unknown_market", func(e *model.Event) { e.Market = "other"; e.RuleID = "extreme-other-BTCUSDT-24h" }},
		{"missing_market", func(e *model.Event) { e.Market = "" }},
		{"symbol_mismatch", func(e *model.Event) { e.Symbol = "ETHUSDT" }},
		{"invalid_symbol", func(e *model.Event) { e.Symbol = "BTC/USDT"; e.RuleID = "extreme-binance-BTC/USDT-24h" }},
		{"lowercase_symbol", func(e *model.Event) { e.Symbol = "btcusdt"; e.RuleID = "extreme-binance-btcusdt-24h" }},
		{"wrong_quote", func(e *model.Event) { e.Symbol = "BTCUSDC"; e.RuleID = "extreme-binance-BTCUSDC-24h" }},
		{"missing_base", func(e *model.Event) { e.Symbol = "USDT"; e.RuleID = "extreme-binance-USDT-24h" }},
		{"window_mismatch", func(e *model.Event) { e.Window = "1h" }},
		{"invalid_window", func(e *model.Event) { e.Window = "24hgarbage" }},
		{"unsupported_window", func(e *model.Event) { e.Window = "2h"; e.RuleID = "extreme-binance-BTCUSDT-2h" }},
	}
	unchanged := invalidatedBy(cfg, cfg, secrets, secrets)
	if unchanged(valid) {
		t.Fatal("valid unchanged extreme event invalidated")
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := valid
			tc.edit(&e)
			if !unchanged(e) {
				t.Fatalf("unrecognized event incorrectly treated as extreme: %+v", e)
			}
		})
	}
}

func TestIndependentExtremeIdentitySupportsScannerWindows(t *testing.T) {
	_, cfg, secrets := reviewController(t, "ordinary")
	next := cfg
	ext := *cfg.Extreme
	ext.NotifyWechat = false
	next.Extreme = &ext
	for _, market := range []string{"binance", "binance_futures"} {
		for _, window := range []struct{ name, duration string }{
			{"5m", "5m0s"}, {"1h", "1h0m0s"}, {"4h", "4h0m0s"}, {"24h", "24h0m0s"},
		} {
			t.Run(market+"-"+window.name, func(t *testing.T) {
				e := model.Event{RuleID: "extreme-" + market + "-BTCUSDT-" + window.name, Market: market, Symbol: "BTCUSDT", Window: window.duration}
				if invalidatedBy(cfg, cfg, secrets, secrets)(e) {
					t.Fatal("unchanged valid extreme event invalidated")
				}
				if !invalidatedBy(cfg, next, secrets, secrets)(e) {
					t.Fatal("muted valid extreme event escaped fencing")
				}
			})
		}
	}
}

func TestIndependentOrdinaryIdentityWinsExactExtremeCollision(t *testing.T) {
	_, cfg, secrets := reviewController(t, "extreme-binance-BTCUSDT-24h")
	e := model.Event{RuleID: cfg.Rules[0].ID, Market: "binance", Symbol: "BTCUSDT", Window: "24h0m0s"}
	next := cfg
	ext := *cfg.Extreme
	ext.NotifyWechat = false
	next.Extreme = &ext
	if invalidatedBy(cfg, next, secrets, secrets)(e) {
		t.Fatal("extreme mute invalidated known ordinary identity")
	}
	next = cfg
	next.Rules = append([]model.Rule(nil), cfg.Rules...)
	next.Rules[0].Threshold++
	if !invalidatedBy(cfg, next, secrets, secrets)(e) {
		t.Fatal("ordinary rule change escaped fencing")
	}
}

func TestIndependentRecordEventRejectsInvalidExtremeIdentity(t *testing.T) {
	c, _, _ := reviewController(t, "ordinary")
	now := time.Now()
	e := model.Event{ID: "bad-extreme", RuleID: "extreme-binance-BTCUSDT-24h", Market: "alpaca", Symbol: "BTCUSDT", Window: "24h0m0s", Threshold: 50, CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	if err := c.RecordEvent(context.Background(), e); err == nil {
		t.Fatal("invalid extreme event persisted")
	}
	stats, err := c.active.db.Stats(context.Background())
	if err != nil || stats["events"] != 0 {
		t.Fatalf("invalid ingress left audit rows: %+v %v", stats, err)
	}
}

func TestIndependentLegacyUnusedEndpointsDoNotHideDefaultHeaderChanges(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	cfg.Endpoints = []config.Endpoint{{ID: "unused", Name: "Unused", URLEnv: "UNUSED_URL", HeadersEnv: "UNUSED_HEADERS"}}
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	nextSecrets := cloneValues(secrets)
	nextSecrets[cfg.Webhook.HeadersEnv] = `{"X-Test":"changed"}`
	if err := c.Apply(cfg, nextSecrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}

func TestIndependentLegacySenderFencesDefaultWithNonemptySnapshotTarget(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	cfg.Rules = append([]model.Rule(nil), cfg.Rules...)
	cfg.Rules[0].WebhookID = "legacy-ignored-target"
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	nextSecrets := cloneValues(secrets)
	nextSecrets[cfg.Webhook.URLEnv] = "http://127.0.0.1:2"
	if err := c.Apply(cfg, nextSecrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}

func TestIndependentLegacySenderIgnoresUnusedNamedEndpointChange(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	cfg.Endpoints = []config.Endpoint{{ID: "unused", Name: "Unused", URLEnv: "UNUSED_URL", HeadersEnv: "UNUSED_HEADERS"}}
	cfg.Rules = append([]model.Rule(nil), cfg.Rules...)
	cfg.Rules[0].WebhookID = "unused"
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e := reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	nextSecrets := cloneValues(secrets)
	nextSecrets["UNUSED_URL"] = "http://127.0.0.1:2"
	if err := c.Apply(cfg, nextSecrets, nil); err != nil {
		t.Fatal(err)
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != e.ID {
		t.Fatalf("unused named endpoint affected legacy sender: %+v %v", jobs, err)
	}
}
