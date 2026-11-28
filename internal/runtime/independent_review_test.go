package runtime

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
)

func reviewController(t *testing.T, ruleID string) (*Controller, config.Config, map[string]string) {
	t.Helper()
	cfg := testConfig(t)
	cfg.Database = filepath.Join(t.TempDir(), "source.db")
	cfg.DryRun = false
	cfg.Binance.BaseURL = "http://127.0.0.1:1"
	cfg.Binance.FuturesURL = "http://127.0.0.1:1"
	cfg.Binance.StocksWSURL = "ws://127.0.0.1:1"
	cfg.Alpaca.DataURL = "http://127.0.0.1:1"
	cfg.Alpaca.TradingURL = "http://127.0.0.1:1"
	cfg.Rules[0].ID = ruleID
	cfg.Webhook.AllowHTTP = true
	ext := config.DefaultExtremeConfig()
	cfg.Extreme = &ext
	secrets := map[string]string{cfg.Webhook.URLEnv: "http://127.0.0.1:1", cfg.Webhook.HeadersEnv: ""}
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), secrets, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	c.extremeScanner.SetURLs("ws://127.0.0.1:1", "ws://127.0.0.1:1")
	t.Cleanup(func() { c.active.close() })
	return c, cfg, secrets
}
func reviewSeed(t *testing.T, db *store.Store, r model.Rule, now time.Time, ttl time.Duration) *model.Event {
	t.Helper()
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
	a := q
	a.Price = 100
	a.Time = now.Add(-r.Window)
	e, err := db.Evaluate(context.Background(), r, q, a, now, ttl, false)
	if err != nil || e == nil {
		t.Fatalf("seed: %v %v", e, err)
	}
	return e
}
func reviewRequireNoDue(t *testing.T, c *Controller, now time.Time) {
	t.Helper()
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 0 {
		t.Fatalf("obsolete task remains pending: id=%s rule=%s threshold=%g target=%q", jobs[0].Event.ID, jobs[0].Event.RuleID, jobs[0].Event.Threshold, jobs[0].Event.WebhookID)
	}
}
func TestIndependentLegacyExtremePrefixChangedRule(t *testing.T) {
	c, cfg, secrets := reviewController(t, "extreme-user")
	now := time.Now()
	reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	cfg.Rules = append([]model.Rule(nil), cfg.Rules...)
	cfg.Rules[0].Threshold = 20
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}
func TestIndependentLegacyExtremePrefixMute(t *testing.T) {
	c, cfg, secrets := reviewController(t, "extreme-user")
	now := time.Now()
	reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	ext := *cfg.Extreme
	ext.NotifyWechat = false
	cfg.Extreme = &ext
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 1 {
		t.Fatalf("extreme-only mute cancelled ordinary task with valid ID extreme-user: due=%d", len(jobs))
	}
}
func TestIndependentFenceOlderThan24Hours(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	cfg.Webhook.TTL = 48 * time.Hour
	now := time.Now()
	reviewSeed(t, c.active.db, cfg.Rules[0], now.Add(-25*time.Hour), cfg.Webhook.TTL)
	cfg.Rules = append([]model.Rule(nil), cfg.Rules...)
	cfg.Rules[0].Threshold = 20
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}
func TestIndependentDestinationDatabaseStaleSnapshot(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	dest := filepath.Join(t.TempDir(), "destination.db")
	db, err := store.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	reviewSeed(t, db, cfg.Rules[0], now, time.Hour)
	db.Close()
	cfg.Database = dest
	cfg.Rules = append([]model.Rule(nil), cfg.Rules...)
	cfg.Rules[0].Threshold = 20
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}
func TestIndependentLegacyEndpointListSecretChange(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	cfg.Endpoints = []config.Endpoint{{ID: "unused", Name: "Unused", URLEnv: "UNUSED_URL", HeadersEnv: "UNUSED_HEADERS"}}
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
