package runtime

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/store"
)

func TestDestinationDatabaseFencesEvenMatchingSnapshots(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	dest := filepath.Join(t.TempDir(), "destination.db")
	db, err := store.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	reviewSeed(t, db, cfg.Rules[0], now.Add(-25*time.Hour), 48*time.Hour)
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.Database = dest
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}

func TestEquitySourceChangePreservesPendingCryptoAlerts(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	now := time.Now()
	ordinary := reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	cfg.Markets.Alpaca.Symbols = []string{"AAPL"}
	equity := cfg.Alerts[0]
	equity.Market = "alpaca"
	equity.Symbol = "AAPL"
	cfg.Alerts = append(cfg.Alerts, equity)
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewSeed(t, c.active.db, c.active.cfg.Rules[1], now, time.Hour)
	cfg.EquitySource = "binance_futures"
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != ordinary.ID {
		t.Fatalf("unrelated crypto pending changed: %+v %v", jobs, err)
	}
}
