package runtime

import (
	"context"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func TestNewRuntimeExpandsOnlySymbolAlertsAndOwnsInput(t *testing.T) {
	cfg := testConfig(t)
	cfg.Markets.Binance.Symbols = append(cfg.Markets.Binance.Symbols, "ETHUSDT")
	cfg.Rules = nil
	c := newController(t, cfg, nil)
	if len(c.active.cfg.Rules) != 1 || len(ConfigWatchlist(c.active.cfg)) != 2 {
		t.Fatal("runtime did not derive alerts and observations independently")
	}
	cfg.Markets.Binance.Symbols[0] = "ALTERED"
	cfg.Alerts[0].Strategies[0].WebhookID = "changed"
	if c.active.cfg.Markets.Binance.Symbols[0] != "BTCUSDT" || c.active.cfg.Alerts[0].Strategies[0].WebhookID != "default" {
		t.Fatal("runtime aliased caller config")
	}
}

func TestIdenticalConditionsHaveIndependentSymbolCooldowns(t *testing.T) {
	cfg := testConfig(t)
	cfg.Markets.Binance.Symbols = append(cfg.Markets.Binance.Symbols, "ETHUSDT")
	second := cfg.Alerts[0]
	second.Symbol = "ETHUSDT"
	cfg.Alerts = append(cfg.Alerts, second)
	c := newController(t, cfg, nil)
	if len(c.active.cfg.Rules) != 2 {
		t.Fatal("missing symbol alert")
	}
	now := time.Now().UTC()
	for _, r := range c.active.cfg.Rules {
		q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
		a := q
		a.Price = 100
		a.Time = now.Add(-r.Window)
		e, err := c.active.db.Evaluate(context.Background(), r, q, a, now, time.Minute, true)
		if err != nil || e == nil {
			t.Fatalf("another symbol suppressed trigger %s %v", r.Symbol, err)
		}
	}
}
