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
	ext := config.DefaultExtremeConfig()
	cfg.Extreme = &ext
	secrets := map[string]string{cfg.Webhook.URLEnv: "http://127.0.0.1:1"}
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
func TestRepairExtremeOnlyApplyPreservesOrdinaryPending(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	now := time.Now()
	e := seedRepairEvent(t, c, cfg.Rules[0], now)
	ext := *cfg.Extreme
	ext.NotifyWechat = false
	cfg.Extreme = &ext
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != e.ID {
		t.Fatalf("extreme-only apply cancelled ordinary job: %+v %v", jobs, err)
	}
}
func TestRepairChangedRulePreservesUnrelatedPending(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	now := time.Now()
	r := cfg.Rules[0]
	r.ID = "eth"
	r.Symbol = "ETHUSDT"
	cfg.Rules = append(cfg.Rules, r)
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	seedRepairEvent(t, c, cfg.Rules[0], now)
	e := seedRepairEvent(t, c, r, now)
	cfg.Rules = append([]model.Rule(nil), cfg.Rules...)
	cfg.Rules[0].Threshold = 20
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != e.ID {
		t.Fatalf("unrelated job lost: %+v %v", jobs, err)
	}
}
func TestRepairFailedExtremeCommitDoesNotCancelOrdinary(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	now := time.Now()
	seedRepairEvent(t, c, cfg.Rules[0], now)
	ext := *cfg.Extreme
	ext.NotifyWechat = false
	cfg.Extreme = &ext
	if err := c.Apply(cfg, secrets, func() error { return errors.New("injected failed config commit") }); err == nil {
		t.Fatal("failed commit accepted")
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("ordinary job lost after failed extreme commit: %+v %v", jobs, err)
	}
}
