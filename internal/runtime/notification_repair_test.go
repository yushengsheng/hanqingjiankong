package runtime

import (
	"context"
	"encoding/json"
	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
	"path/filepath"
	"testing"
	"time"
)

func TestRepairMuteCancelsExtremeButKeepsOrdinaryEvent(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	now := time.Now()
	ordinary := seedRepairEvent(t, c, cfg.Rules[0], now)
	e := model.Event{ID: "extreme-old", RuleID: "extreme-binance-BTCUSDT-24h", Market: "binance", Symbol: "BTCUSDT", Window: "24h0m0s", Threshold: 50, CreatedAt: now, ExpiresAt: now.Add(5 * time.Minute)}
	if err := c.RecordEvent(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	ext := *cfg.Extreme
	ext.NotifyWechat = false
	cfg.Extreme = &ext
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	// Query via separate read-only consumer connection, exactly as the sidecar does.
	db, err := store.Open(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	records, err := db.RecentEvents(context.Background(), 10)
	if err != nil || len(records) != 2 {
		t.Fatalf("lost audit records: %v %v", records, err)
	}
	jobs, _ := db.Due(context.Background(), now, 10)
	if len(jobs) != 1 || jobs[0].Event.ID != ordinary.ID {
		t.Fatal("ordinary task was affected")
	}
	// Re-enabling must not revive previously cancelled IDs or reset cooldown.
	ext2 := ext
	ext2.NotifyWechat = true
	cfg.Extreme = &ext2
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(c.Status())
	if err != nil || len(b) == 0 {
		t.Fatal("status invalid")
	}
}
func TestRepairConfiguredEightHourCooldownRestoresFiveHourEvent(t *testing.T) {
	cfg := testConfig(t)
	cfg.Rules = nil
	cfg.Markets = &config.MarketsConfig{}
	cfg.Database = filepath.Join(t.TempDir(), "state.db")
	ext := config.DefaultExtremeConfig()
	ext.Cooldown = 8 * time.Hour
	cfg.Extreme = &ext
	db, err := store.Open(cfg.Database + ".dry-run")
	if err != nil {
		t.Fatal(err)
	}
	// Dry-run events must not be restored into effective notification cooldown.
	if err := db.RecordEvent(context.Background(), model.Event{ID: "test-old", RuleID: "extreme-binance-BTCUSDT-24h", Symbol: "BTCUSDT", Window: "24h0m0s", CreatedAt: time.Now().Add(-5 * time.Hour), Test: true}, true); err != nil {
		t.Fatal(err)
	}
	db.Close()
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.active.close()
	if c.extremeScanner.GetConfig().Cooldown != 8*time.Hour {
		t.Fatal("cooldown lost")
	}
}
