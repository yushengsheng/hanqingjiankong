package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEquitySourceConfigDefaultsAndModernRoundTrip(t *testing.T) {
	defaults, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	if defaults.EquitySource != "binance_stocks" || defaults.Binance.FuturesURL != "https://fapi.binance.com" {
		t.Fatal("missing Binance stock or futures source defaults")
	}
	cfg, err := Parse([]byte("equity_source: binance_futures\nbinance:\n  futures_url: http://127.0.0.1:1234\n" + symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "equity_source: binance_futures") || !strings.Contains(string(raw), "futures_url: http://127.0.0.1:1234") {
		t.Fatalf("source lost: %s", raw)
	}
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	restored, err := Load(path)
	if err != nil || !reflect.DeepEqual(cfg, restored) {
		t.Fatalf("roundtrip: %v", err)
	}
	copied, err := WithMarkets(cfg, *cfg.Markets)
	if err != nil {
		t.Fatal(err)
	}
	copied.Alerts[0].Strategies[0].Threshold = 99
	copied.Endpoints[0].Name = "different"
	copied.Markets.Binance.Symbols[0] = "OTHER"
	if cfg.Alerts[0].Strategies[0].Threshold != 5 || cfg.Endpoints[0].Name == "different" || cfg.Markets.Binance.Symbols[0] != "BTCUSDT" {
		t.Fatal("modern config aliases input")
	}
}

func TestEquitySourceConfigStrictValuesAndNoSymbolMigration(t *testing.T) {
	for _, prefix := range []string{"equity_source: other\n", "equity_source: Binance_Futures\n", "equity_source: ''\n", "equity_source: 42\n", "binance:\n  futures_url: http://example.invalid\n", "binance:\n  futures_url: https://user:secret@example.invalid\n", "binance:\n  futures_url: https://example.invalid?secret=private\n"} {
		if _, err := Parse([]byte(prefix + symbolAlertsYAML)); err == nil {
			t.Fatalf("accepted %q", prefix)
		}
	}
	cfg, err := Parse([]byte("equity_source: binance_futures\nmarkets:\n  alpaca:\n    symbols: [QQQUSDT]\nalerts: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Markets.Alpaca.Symbols[0] != "QQQUSDT" {
		t.Fatal("persisted symbol silently migrated")
	}
	if _, err := Parse([]byte("equity_source: binance_futures\nmarkets:\n  alpaca:\n    symbols: [qqq/usdt]\nalerts: []\n")); err == nil {
		t.Fatal("YAML unexpectedly normalizes API aliases")
	}
	cfg.EquitySource = "unknown"
	if _, err := Marshal(cfg); err == nil {
		t.Fatal("Marshal accepted unknown source")
	}
	cfg.EquitySource = "binance_futures"
	cfg.Binance.FuturesURL = "http://unsafe.invalid"
	if _, err := Marshal(cfg); err == nil {
		t.Fatal("Marshal accepted unsafe futures URL")
	}
}
