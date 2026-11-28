package runtime

import (
	"context"
	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func TestRepairIncreasingCooldownReloadsOlderCommittedEvents(t *testing.T) {
	cfg := testConfig(t)
	cfg.DryRun = false
	cfg.Rules = nil
	cfg.Markets = &config.MarketsConfig{}
	cfg.Database = filepath.Join(t.TempDir(), "cooldown.db")
	e := config.DefaultExtremeConfig()
	cfg.Extreme = &e
	db, err := store.Open(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	old := model.Event{ID: "five-hours-old", RuleID: "extreme-binance-BTCUSDT-24h", Market: "binance", Symbol: "BTCUSDT", Window: "24h0m0s", CreatedAt: time.Now().Add(-5 * time.Hour)}
	if err := db.RecordEvent(context.Background(), old, false); err != nil {
		t.Fatal(err)
	}
	db.Close()
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.active.close()
	e2 := e
	e2.Cooldown = 8 * time.Hour
	cfg.Extreme = &e2
	if err := c.Apply(cfg, nil, nil); err != nil {
		t.Fatal(err)
	}
	alerts := reflect.ValueOf(c.extremeScanner).Elem().FieldByName("lastAlerts")
	if !alerts.MapIndex(reflect.ValueOf("BTCUSDT:24h")).IsValid() {
		t.Fatal("increased cooldown forgot five-hour committed event from same database")
	}
}
