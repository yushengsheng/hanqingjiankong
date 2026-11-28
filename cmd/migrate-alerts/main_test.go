package main

import (
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"marketwatch/internal/config"
	"marketwatch/internal/webpanel"
)

func TestOfflineMigrationPreservesSecretsSymbolsAndMode(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.yaml")
	state := filepath.Join(dir, "state.json")
	output := filepath.Join(dir, "migrated.json")
	legacy := []byte("dry_run: true\nmarkets:\n  binance:\n    symbols: [BTCUSDT, ETHUSDT]\n    strategies:\n      - id: old\n        window: 1h\n        threshold_percent: 5\n        direction: both\n  alpaca:\n    symbols: []\n    strategies: []\n")
	if err := os.WriteFile(base, legacy, 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Parse(legacy)
	if err != nil {
		t.Fatal(err)
	}
	secrets := map[string]string{cfg.Webhook.URLEnv: "https://example.invalid/Secret-Case?token=Hidden", cfg.Webhook.HeadersEnv: `{"Authorization":"Bearer CaseSensitive"}`, cfg.Alpaca.KeyEnv: "KeyExact", cfg.Alpaca.SecretEnv: "SecretExact"}
	doc, err := json.Marshal(map[string]any{"version": 1, "config": string(legacy), "secrets": secrets})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(state, doc, 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestMigrationHelperProcess$", "--", "--config", base, "--state", state, "--output", output)
	cmd.Env = append(os.Environ(), "MARKET_MIGRATION_TEST_HELPER=1")
	got, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("migration failed %v: %s", err, got)
	}
	for _, secret := range secrets {
		if strings.Contains(string(got), secret) {
			t.Fatal("migration printed secret")
		}
	}
	restored, ss, err := webpanel.LoadManaged(output, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Alerts == nil || len(*restored.Alerts) != 0 || len(restored.Rules) != 0 {
		t.Fatal("old alerts not removed")
	}
	if !reflect.DeepEqual(ss, secrets) || !reflect.DeepEqual(restored.Markets.Binance.Symbols, cfg.Markets.Binance.Symbols) || restored.DryRun != cfg.DryRun {
		t.Fatal("migration changed retained state")
	}
	if len(restored.Endpoints) != 1 || restored.Endpoints[0].ID != "default" || restored.Endpoints[0].URLEnv != cfg.Webhook.URLEnv {
		t.Fatal("old endpoint was not retained by reference")
	}
	st, err := os.Stat(output)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("migration output must have mode600")
	}
	original, _ := os.ReadFile(state)
	if string(original) != string(doc) {
		t.Fatal("migration overwrote original state")
	}
	cmd = exec.Command(os.Args[0], "-test.run=^TestMigrationHelperProcess$", "--", "--config", base, "--state", state, "--output", output)
	cmd.Env = append(os.Environ(), "MARKET_MIGRATION_TEST_HELPER=1")
	if err := cmd.Run(); err == nil {
		t.Fatal("migration overwrote existing output")
	}
}

func TestMigrationHelperProcess(t *testing.T) {
	if os.Getenv("MARKET_MIGRATION_TEST_HELPER") != "1" {
		return
	}
	for i, arg := range os.Args {
		if arg == "--" {
			os.Args = append([]string{os.Args[0]}, os.Args[i+1:]...)
			break
		}
	}
	flag.CommandLine = flag.NewFlagSet("migrate-alerts", flag.ExitOnError)
	main()
	os.Exit(0)
}
