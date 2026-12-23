package runtime

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
)

func repairLiveController(t *testing.T) (*Controller, config.Config, map[string]string) {
	t.Helper()
	cfg := testConfig(t)
	cfg.Database = filepath.Join(t.TempDir(), "live.db")
	cfg.DryRun = false
	cfg.Webhook.AllowHTTP = true
	secrets := map[string]string{cfg.Endpoints[0].URLEnv: "http://127.0.0.1:1"}
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), secrets, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.active.close() })
	return c, cfg, secrets
}
func seedRepairEvent(t *testing.T, c *Controller, r model.Rule, now time.Time) *model.Event {
	t.Helper()
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
	a := q
	a.Price = 100
	a.Time = now.Add(-r.Window)
	e, err := c.active.db.Evaluate(context.Background(), r, q, a, now, time.Hour, false)
	if err != nil || e == nil {
		t.Fatalf("seed: %v %v", e, err)
	}
	return e
}
func TestTemplateOnlyApplyPreservesPending(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	now := time.Now()
	e := seedRepairEvent(t, c, cfg.Rules[0], now)
	cfg.Templates = []config.AlertTemplate{{ID: "watch", Name: "My list"}}
	old := c.active
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	if c.active != old || len(c.active.cfg.Templates) != 1 || c.active.cfg.Templates[0].ID != "watch" {
		t.Fatal("template save did not update the existing monitor")
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != e.ID {
		t.Fatalf("template-only apply cancelled ordinary job: %+v %v", jobs, err)
	}
}
func TestRepairChangedRulePreservesUnrelatedPending(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	now := time.Now()
	cfg.Markets.Binance.Symbols = append(cfg.Markets.Binance.Symbols, "ETHUSDT")
	second := cfg.Alerts[0]
	second.Symbol = "ETHUSDT"
	cfg, err := config.WithAlerts(cfg, append(cfg.Alerts, second), cfg.Endpoints)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	seedRepairEvent(t, c, cfg.Rules[0], now)
	e := seedRepairEvent(t, c, cfg.Rules[1], now)
	cfg.Alerts[0].Strategies[0].Threshold = 20
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != e.ID {
		t.Fatalf("unrelated job lost: %+v %v", jobs, err)
	}
}
func TestFailedTemplateCommitDoesNotCancelPending(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	now := time.Now()
	seedRepairEvent(t, c, cfg.Rules[0], now)
	cfg.Templates = []config.AlertTemplate{{ID: "watch", Name: "My list"}}
	if err := c.Apply(cfg, secrets, func() error { return errors.New("injected failed config commit") }); err == nil {
		t.Fatal("failed commit accepted")
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("ordinary job lost after failed template commit: %+v %v", jobs, err)
	}
}
