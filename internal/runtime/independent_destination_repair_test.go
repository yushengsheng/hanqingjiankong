package runtime

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/store"
)

func reviewCancelled(t *testing.T, path, id string) bool {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM notification_cancellations WHERE event_id=?", id).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count == 1
}

func TestIndependentDestinationDatabaseFencesEvenMatchingSnapshotsAndIM(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	dest := filepath.Join(t.TempDir(), "destination.db")
	db, err := store.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	ordinary := reviewSeed(t, db, cfg.Rules[0], now.Add(-25*time.Hour), 48*time.Hour)
	im := model.Event{ID: "destination-im", RuleID: "extreme-binance-BTCUSDT-24h", Market: "binance", Symbol: "BTCUSDT", Window: "24h0m0s", CreatedAt: now.Add(-25 * time.Hour), ExpiresAt: now.Add(time.Hour)}
	expired := im
	expired.ID = "expired-im"
	expired.ExpiresAt = now.Add(-time.Hour)
	for _, e := range []model.Event{im, expired} {
		if err := db.RecordEvent(context.Background(), e, false); err != nil {
			db.Close()
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	cfg.Database = dest
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
	for _, id := range []string{ordinary.ID, im.ID} {
		if !reviewCancelled(t, dest, id) {
			t.Errorf("destination legacy event %s not fenced", id)
		}
	}
	if !reviewCancelled(t, dest, expired.ID) {
		t.Error("expired IM may be deferred for session recovery and must be fenced")
	}
}

func TestIndependentSourceChangePreservesUnrelatedOldDatabaseTargets(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	now := time.Now()
	ordinary := reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	equityRule := cfg.Rules[0]
	equityRule.ID = "equity"
	equityRule.Market = "alpaca"
	equityRule.Symbol = "AAPL"
	cfg.Rules = append(append([]model.Rule(nil), cfg.Rules...), equityRule)
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	equity := reviewSeed(t, c.active.db, equityRule, now, time.Hour)
	cfg.EquitySource = "binance_stocks"
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != ordinary.ID {
		t.Fatalf("unrelated crypto pending changed: %+v %v", jobs, err)
	}
	if !reviewCancelled(t, cfg.Database, equity.ID) {
		t.Fatal("obsolete equity feed not fenced")
	}
	if reviewCancelled(t, cfg.Database, ordinary.ID) {
		t.Fatal("unrelated crypto IM cancelled")
	}
}
