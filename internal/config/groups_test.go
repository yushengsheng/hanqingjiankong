package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestMarketSchemaIsStrict(t *testing.T) {
	for name, text := range map[string]string{
		"null markets":           "markets: null\n",
		"unknown market":         "markets:\n  kraken: {}\n",
		"unknown group field":    "markets:\n  binance:\n    symbol: BTCUSDT\n",
		"unknown strategy field": strings.Replace(symbolAlertsYAML, "id: rise", "id: rise\n        market: binance", 1),
		"numeric symbol":         strings.Replace(symbolAlertsYAML, "[BTCUSDT, ETHUSDT]", "[123]", 1),
		"null symbols":           strings.Replace(symbolAlertsYAML, "[BTCUSDT, ETHUSDT]", "null", 1),
		"null strategy default":  strings.Replace(symbolAlertsYAML, "id: rise", "id: rise\n        cooldown: null", 1),
		"numeric duration":       strings.Replace(symbolAlertsYAML, "window: 1h", "window: 60", 1),
		"duplicate symbols":      strings.Replace(symbolAlertsYAML, "[BTCUSDT, ETHUSDT]", "[BTCUSDT, BTCUSDT]", 1),
		"shared strategies":      "markets:\n  binance:\n    strategies: []\n",
		"flat rules":             symbolAlertsYAML + "rules: []\n",
		"retired broker":         symbolAlertsYAML + "equity_source: alpaca\n",
		"unused broker settings": symbolAlertsYAML + "alpaca: {}\n",
		"global webhook":         symbolAlertsYAML + "webhook: {url_env: FOO}\n",
		"retired monitoring":     symbolAlertsYAML + "extreme: {}\n",
		"retired stock alerts":   symbolAlertsYAML + "stock_extreme: {}\n",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(text)); err == nil {
				t.Fatal("accepted invalid configuration")
			}
		})
	}
}

func TestMarketsValidateCapsWithoutCompilingAlerts(t *testing.T) {
	base, err := Parse([]byte("markets: {}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if base.Alerts == nil || base.Markets == nil || len(base.Rules) != 0 {
		t.Fatal("empty watchlists should be idle")
	}
	for _, prefix := range []string{"history_retention: 0s\n", "history_retention: -1d\n"} {
		if _, err := Parse([]byte(prefix + "markets: {}\n")); err == nil {
			t.Fatal("idle config accepted nonpositive history retention")
		}
	}
	symbols := make([]string, 101)
	for i := range symbols {
		symbols[i] = fmt.Sprintf("S%d", i)
	}
	for _, group := range [][]string{symbols, {"BTCUSDT", "BTCUSDT"}, {"btcusdt"}, {strings.Repeat("A", 33)}} {
		if _, err := WithMarkets(base, MarketsConfig{Binance: MarketGroup{Symbols: group}}); err == nil {
			t.Fatal("accepted invalid market group")
		}
	}
	both := MarketGroup{Symbols: symbols[:100]}
	got, err := WithMarkets(base, MarketsConfig{Binance: both, Alpaca: both})
	if err != nil || len(got.Rules) != 0 {
		t.Fatalf("watchlist boundary: %v", err)
	}
	got.Markets.Alpaca.Symbols[0] = "invalid"
	if got.Markets.Binance.Symbols[0] != "S0" || symbols[0] != "S0" {
		t.Fatal("market symbols share mutable storage")
	}
	if _, err := Marshal(got); err == nil {
		t.Fatal("Marshal accepted invalid symbol")
	}
}

func TestSnapshotOwnsTemplatesAndRebuildsRules(t *testing.T) {
	cfg, err := Parse([]byte(symbolAlertsYAML + `templates:
  - id: one
    name: Trend
    strategies:
      - id: rise
        window: 1h
        threshold_percent: 5
        direction: up
`))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Rules[0].Threshold = 123
	normalized, err := WithMarkets(cfg, *cfg.Markets)
	if err != nil {
		t.Fatal(err)
	}
	if normalized.Rules[0].Threshold != 5 || cfg.Rules[0].Threshold != 123 {
		t.Fatal("compiled rules must be independent and derived from alerts")
	}
	raw, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Parse(raw)
	if err != nil || !reflect.DeepEqual(normalized, restored) {
		t.Fatalf("template round-trip: %v", err)
	}
	normalized.Templates[0].Strategies[0].Threshold = 0
	if cfg.Templates[0].Strategies[0].Threshold != 5 {
		t.Fatal("template strategies alias caller")
	}
	if _, err := Marshal(normalized); err == nil {
		t.Fatal("accepted invalid template parameter")
	}
	normalized.Templates[0].Strategies[0].Threshold = 3
	normalized.Templates[0].Strategies[0].Paused = true
	if _, err := Marshal(normalized); err == nil {
		t.Fatal("paused template accepted")
	}
}

func TestDistributedConfigurations(t *testing.T) {
	for _, path := range []string{"../../config.example.yaml", "../../deploy/config.default.yaml"} {
		cfg, err := Load(path)
		if err != nil {
			t.Fatal(err)
		}
		if !cfg.DryRun || cfg.EquitySource != "binance_stocks" || len(cfg.Rules) != 0 || len(cfg.Endpoints) != 0 {
			t.Fatal("sample configuration should start without live alerts or destinations")
		}
	}
}
