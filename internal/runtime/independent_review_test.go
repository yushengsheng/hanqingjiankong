package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
)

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
func TestIndependentFenceOlderThan24Hours(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	cfg.Webhook.TTL = 48 * time.Hour
	now := time.Now()
	reviewSeed(t, c.active.db, cfg.Rules[0], now.Add(-25*time.Hour), cfg.Webhook.TTL)
	cfg.Alerts[0].Strategies[0].Threshold = 20
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}
func TestIndependentDestinationDatabaseStaleSnapshot(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	dest := filepath.Join(t.TempDir(), "destination.db")
	db, err := store.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	reviewSeed(t, db, cfg.Rules[0], now, time.Hour)
	db.Close()
	cfg.Database = dest
	cfg.Alerts[0].Strategies[0].Threshold = 20
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}
func TestEndpointURLChangeFencesPendingNotifications(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	cfg.Endpoints = append(cfg.Endpoints, config.Endpoint{ID: "unused", Name: "Unused", URLEnv: "UNUSED_URL", HeadersEnv: "UNUSED_HEADERS"})
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	nextSecrets := cloneValues(secrets)
	nextSecrets[cfg.Endpoints[0].URLEnv] = "http://127.0.0.1:2"
	if err := c.Apply(cfg, nextSecrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}
