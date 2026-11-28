package runtime

import (
	"context"
	"io"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
)

func TestNewRuntimeExpandsMarketsInsteadOfStaleRules(t *testing.T) {
	cfg, err := config.Parse([]byte("markets:\n binance:\n  symbols: [BTCUSDT]\n  strategies:\n   - id: hour\n     window: 1h\n     threshold_percent: 5\n     direction: both\n alpaca:\n  symbols: []\n  strategies: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Markets.Binance.Symbols = append(cfg.Markets.Binance.Symbols, "ETHUSDT")
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), nil, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.active.cfg.Rules) != 2 {
		t.Fatal("runtime used stale flattened rules instead of current watchlist")
	}
	cfg.Markets.Binance.Symbols[0] = "ALTERED"
	if c.active.cfg.Markets.Binance.Symbols[0] != "BTCUSDT" {
		t.Fatal("runtime aliased caller market slices")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = c.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSharedStrategyPerSymbolCooldownIsIndependent(t *testing.T) {
	cfg, err := config.Parse([]byte("markets:\n binance:\n  symbols: [BTCUSDT, ETHUSDT]\n  strategies:\n   - id: hour\n     window: 1h\n     threshold_percent: 5\n     direction: both\n alpaca:\n  symbols: []\n  strategies: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), nil, nil, io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now().UTC()
	for _, r := range cfg.Rules {
		q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
		a := q
		a.Price = 100
		a.Time = now.Add(-r.Window)
		e, err := c.active.db.Evaluate(ctx, r, q, a, now, time.Minute, true)
		if err != nil || e == nil {
			t.Fatalf("another symbol suppressed trigger %s %v", r.Symbol, err)
		}
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if err = c.Run(cancelled); err != nil {
		t.Fatal(err)
	}
}
