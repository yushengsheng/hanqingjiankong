package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"marketwatch/internal/config"
	"marketwatch/internal/webpanel"
)

func TestOfflineEquitySwitchKeepsModernAlertsSecretsAndLiveMode(t *testing.T) {
	testOfflineSourceSwitch(t, "binance_futures")
}

func TestOfflineCashStockSwitchKeepsExistingPolicies(t *testing.T) {
	testOfflineSourceSwitch(t, "binance_stocks")
}

func testOfflineSourceSwitch(t *testing.T, source string) {
	t.Helper()
	dir := t.TempDir()
	base := filepath.Join(dir, "base.yaml")
	state := filepath.Join(dir, "state.json")
	output := filepath.Join(dir, "changed.json")
	raw := []byte("dry_run: false\nmarkets:\n binance:\n  symbols: [BTCUSDT]\n  strategies: []\n alpaca:\n  symbols: [QQQ]\n  strategies: []\nendpoints:\n - id: saved\n   name: Saved destination\n   url_env: SWITCH_NOTIFY_URL\n   headers_env: SWITCH_NOTIFY_HEADERS\nalerts:\n - market: binance\n   symbol: BTCUSDT\n   strategies:\n    - id: hour\n      window: 1h\n      direction: both\n      threshold_percent: 5\n      webhook_id: saved\n")
	if err := os.WriteFile(base, raw, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{"SWITCH_NOTIFY_URL": "https://example.invalid/PrivateToken", "SWITCH_NOTIFY_HEADERS": `{"Authorization":"Bearer ExactCase"}`}
	data, _ := json.Marshal(map[string]any{"version": 1, "config": string(raw), "secrets": secrets})
	if err = os.WriteFile(state, data, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMigrationHelperProcess$", "--", "--config", base, "--state", state, "--output", output, "--equity-source", source)
	cmd.Env = append(os.Environ(), "MARKET_MIGRATION_TEST_HELPER=1")
	result, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("explicit source-only migration failed %v: %s", err, result)
	}
	migrated, ss, err := webpanel.LoadManaged(output, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if migrated.EquitySource != source || migrated.DryRun || !reflect.DeepEqual(ss, secrets) || !reflect.DeepEqual(migrated.Alerts, cfg.Alerts) || !reflect.DeepEqual(migrated.Markets, cfg.Markets) || !reflect.DeepEqual(migrated.Endpoints, cfg.Endpoints) {
		t.Fatal("source-only migration changed user configuration")
	}
	before, _ := config.Marshal(cfg)
	migrated.EquitySource = cfg.EquitySource
	after, _ := config.Marshal(migrated)
	if string(before) != string(after) {
		t.Fatal("source switch changed unrelated runtime settings")
	}
}
