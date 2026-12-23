package config

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

const symbolAlertsYAML = `markets:
  binance:
    symbols: [BTCUSDT, ETHUSDT]
  alpaca:
    symbols: [AAPL]
endpoints:
  - id: desk
    name: Desk
    url_env: DESK_URL
    headers_env: DESK_HEADERS
alerts:
  - market: binance
    symbol: BTCUSDT
    strategies:
      - id: rise
        window: 1h
        threshold_percent: 5
        direction: up
        webhook_id: desk
`

func TestSymbolAlertsParseAndRoundTrip(t *testing.T) {
	cfg, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Rules) != 1 || cfg.Rules[0].Symbol != "BTCUSDT" || cfg.Rules[0].Cooldown != time.Hour {
		t.Fatalf("wrong symbol-local expansion: %+v", cfg.Rules)
	}
	data, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "\nrules:") {
		t.Fatal("modern YAML emitted legacy rules")
	}
	again, err := Parse(data)
	if err != nil || !reflect.DeepEqual(cfg, again) {
		t.Fatalf("modern roundtrip changed config: %v\n%s", err, data)
	}
}

func TestSymbolAlertsRejectDanglingTargetAndUnobservedInstrument(t *testing.T) {
	for name, text := range map[string]string{
		"dangling target":     strings.Replace(symbolAlertsYAML, "webhook_id: desk", "webhook_id: missing", 1),
		"unobserved":          strings.Replace(symbolAlertsYAML, "symbol: BTCUSDT", "symbol: SOLUSDT", 1),
		"missing markets":     "alerts: []\nendpoints: []\n",
		"duplicate symbol":    symbolAlertsYAML + "  - market: binance\n    symbol: BTCUSDT\n    strategies: []\n",
		"duplicate condition": symbolAlertsYAML + "      - id: rise\n        window: 1h\n        threshold_percent: 2\n        direction: up\n        webhook_id: desk\n",
		"invalid parameter":   strings.Replace(symbolAlertsYAML, "threshold_percent: 5", "threshold_percent: 0", 1),
		"secret reuse":        strings.Replace(symbolAlertsYAML, "DESK_HEADERS", "DESK_URL", 1),
		"empty endpoint name": strings.Replace(symbolAlertsYAML, "Desk", "\"  \"", 1),
		"invalid endpoint ID": strings.Replace(symbolAlertsYAML, "id: desk", "id: ../desk", 1),
		"invalid env":         strings.Replace(symbolAlertsYAML, "DESK_URL", "secret-value", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(text)); err == nil {
				t.Fatal("accepted invalid symbol alerts")
			}
		})
	}
}

func TestWithAlertsOwnsConfigurationAndProtectsReferences(t *testing.T) {
	base, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	alerts := append([]SymbolAlert(nil), base.Alerts...)
	alerts[0].Strategies = append([]AlertStrategy(nil), alerts[0].Strategies...)
	endpoints := append([]Endpoint(nil), base.Endpoints...)
	got, err := WithAlerts(base, alerts, endpoints)
	if err != nil {
		t.Fatal(err)
	}
	if got.Alerts == nil || len(got.Rules) != 1 || got.Rules[0].WebhookID != "desk" {
		t.Fatalf("missing authoritative alerts: %+v", got)
	}
	if _, err := WithAlerts(base, alerts, nil); err == nil {
		t.Fatal("removed referenced endpoint")
	}
	got.Markets.Binance.Symbols[0] = "SOLUSDT"
	got.Endpoints[0].Name = "changed"
	got.Alerts[0].Strategies[0].Threshold = 99
	if base.Markets.Binance.Symbols[0] != "BTCUSDT" || base.Endpoints[0].Name != "Desk" || base.Alerts[0].Strategies[0].Threshold != 5 || alerts[0].Strategies[0].Threshold != 5 {
		t.Fatal("WithAlerts aliases input")
	}
}

func TestSymbolAlertsWatchlistDoesNotInheritAndPreservesModernRules(t *testing.T) {
	base, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	markets := *base.Markets
	markets.Binance.Symbols = []string{"ETHUSDT", "BTCUSDT", "SOLUSDT"}
	got, err := WithMarkets(base, markets)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rules) != 1 || got.Rules[0] != base.Rules[0] {
		t.Fatal("watchlist replaced or inherited modern rules")
	}
	got.Alerts[0].Strategies[0].Threshold = 99
	got.Endpoints[0].Name = "changed"
	if base.Alerts[0].Strategies[0].Threshold != 5 || base.Endpoints[0].Name != "Desk" {
		t.Fatal("WithMarkets aliases modern alerts or endpoints")
	}
}

func TestPausedConditionRemainsValidatedAndDoesNotCompile(t *testing.T) {
	cfg, err := Parse([]byte(symbolAlertsYAML + "        paused: true\ndefault_webhook_id: desk\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Rules) != 0 || !cfg.Alerts[0].Strategies[0].Paused {
		t.Fatal("pause should retain the condition without enabling an active rule")
	}
	data, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(data)
	if err != nil || !reflect.DeepEqual(again, cfg) {
		t.Fatalf("paused condition failed round-trip: %v", err)
	}
	cfg.DefaultWebhookID = "missing"
	if _, err := Marshal(cfg); err == nil {
		t.Fatal("accepted a missing default target")
	}
	cfg.DefaultWebhookID = ""
	cfg.Alerts[0].Strategies[0].Threshold = 0
	if _, err := Marshal(cfg); err == nil {
		t.Fatal("accepted an invalid paused condition")
	}
}

func TestSymbolAlertIDsRemainStableAcrossEditsAndDestinations(t *testing.T) {
	base, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	alerts := append([]SymbolAlert{}, base.Alerts...)
	alerts[0].Strategies = append([]AlertStrategy{}, alerts[0].Strategies...)
	alerts[0].Strategies[0].Threshold = 10
	alerts[0].Strategies[0].WebhookID = "second"
	endpoints := append([]Endpoint{}, base.Endpoints...)
	endpoints = append(endpoints, Endpoint{ID: "second", Name: strings.Repeat("名", 80), URLEnv: "SECOND_URL", HeadersEnv: "SECOND_HEADERS"})
	got, err := WithAlerts(base, alerts, endpoints)
	if err != nil {
		t.Fatal(err)
	}
	if got.Rules[0].ID != base.Rules[0].ID || got.Rules[0].WebhookID != "second" {
		t.Fatal("retarget changed stable identity or lost destination")
	}
	data, err := Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Parse(data)
	if err != nil || !reflect.DeepEqual(got, restored) {
		t.Fatalf("edited modern config failed roundtrip: %v", err)
	}
	alerts = append(alerts, SymbolAlert{Market: "alpaca", Symbol: "AAPL", Strategies: alerts[0].Strategies})
	got, err = WithAlerts(base, alerts, endpoints)
	if err != nil || len(got.Rules) != 2 || got.Rules[0].ID == got.Rules[1].ID {
		t.Fatalf("strategy IDs not instrument-local: %v", err)
	}
}

func TestSymbolAlertsValidateRuleRoutingMetadata(t *testing.T) {
	cfg, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"", "missing"} {
		cfg.Alerts[0].Strategies[0].WebhookID = id
		if _, err := Marshal(cfg); err == nil {
			t.Fatalf("accepted modern rule target %q", id)
		}
	}
}

func TestSymbolAlertsExportersRejectMissingObservationAuthority(t *testing.T) {
	cfg, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Markets = nil
	if _, err := Marshal(cfg); err == nil {
		t.Fatal("Marshal discarded modern alerts without markets")
	}
	if _, err := WithAlerts(cfg, cfg.Alerts, cfg.Endpoints); err == nil {
		t.Fatal("WithAlerts discarded modern alerts without markets")
	}
}

func TestSymbolAlertsStrictTypesAndLimits(t *testing.T) {
	for name, text := range map[string]string{
		"null alerts":            strings.Replace(symbolAlertsYAML, "alerts:\n  - market: binance", "alerts: null\nignored:\n  - market: binance", 1),
		"null endpoints":         strings.Replace(symbolAlertsYAML, "endpoints:\n  - id: desk", "endpoints: null\nignored:\n  - id: desk", 1),
		"numeric target":         strings.Replace(symbolAlertsYAML, "webhook_id: desk", "webhook_id: 42", 1),
		"numeric name":           strings.Replace(symbolAlertsYAML, "name: Desk", "name: 42", 1),
		"unknown condition key":  strings.Replace(symbolAlertsYAML, "webhook_id: desk", "webhook_id: desk\n        bogus: x", 1),
		"long name":              strings.Replace(symbolAlertsYAML, "Desk", strings.Repeat("名", 81), 1),
		"duplicate endpoint":     strings.Replace(symbolAlertsYAML, "alerts:\n", "  - id: desk\n    name: second\n    url_env: SECOND_URL\n    headers_env: SECOND_HEADERS\nalerts:\n", 1),
		"reused endpoint secret": strings.Replace(symbolAlertsYAML, "alerts:\n", "  - id: second\n    name: second\n    url_env: DESK_URL\n    headers_env: SECOND_HEADERS\nalerts:\n", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(text)); err == nil {
				t.Fatal("accepted invalid modern YAML")
			}
		})
	}
	base, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	endpoints := []Endpoint{}
	for i := 0; i < 21; i++ {
		endpoints = append(endpoints, Endpoint{ID: fmt.Sprintf("e%d", i), Name: "named", URLEnv: fmt.Sprintf("E%d_URL", i), HeadersEnv: fmt.Sprintf("E%d_HEADERS", i)})
	}
	if _, err := WithAlerts(base, nil, endpoints); err == nil {
		t.Fatal("accepted 21 endpoints")
	}
	if _, err := WithAlerts(base, nil, endpoints[:20]); err != nil {
		t.Fatal(err)
	}
	a := base.Alerts[0]
	strategy := a.Strategies[0]
	a.Strategies = nil
	for i := 0; i < 11; i++ {
		s := strategy
		s.ID = fmt.Sprintf("s%d", i)
		a.Strategies = append(a.Strategies, s)
	}
	if _, err := WithAlerts(base, []SymbolAlert{a}, base.Endpoints); err == nil {
		t.Fatal("accepted 11 conditions per symbol")
	}
	markets := *base.Markets
	markets.Binance.Symbols = nil
	alerts := []SymbolAlert{}
	for i := 0; i < 51; i++ {
		symbol := fmt.Sprintf("S%d", i)
		markets.Binance.Symbols = append(markets.Binance.Symbols, symbol)
		alerts = append(alerts, SymbolAlert{Market: "binance", Symbol: symbol, Strategies: a.Strategies[:10]})
	}
	empty := []SymbolAlert{}
	base.Alerts = empty
	base, err = WithMarkets(base, markets)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := WithAlerts(base, alerts, base.Endpoints); err == nil {
		t.Fatal("accepted over 500 conditions")
	}
	if _, err := WithAlerts(base, alerts[:50], base.Endpoints); err != nil {
		t.Fatal(err)
	}
}

func TestPreparedSnapshotOwnsInputsAndMatchesReload(t *testing.T) {
	cfg, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	expected := cfg.Rules[0]
	cfg.Rules[0].Threshold = 99
	paused := cfg.Alerts[0].Strategies[0]
	paused.ID, paused.Paused = "paused", true
	cfg.Alerts[0].Strategies = append(cfg.Alerts[0].Strategies, paused)
	cfg.Templates = []AlertTemplate{{ID: "later", Name: "Later", Strategies: cfg.Alerts[0].Strategies[:1]}}
	saved, data, err := PrepareSnapshot(cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Templates[0].Strategies[0].Threshold = 30
	cfg.Endpoints[0].Name = "changed"
	cfg.Markets.Binance.Symbols[0] = "CHANGED"
	reloaded, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved.Rules) != 1 || saved.Rules[0] != expected || !reflect.DeepEqual(saved, reloaded) {
		t.Fatal("snapshot changed with input or compiled different rules on reload")
	}
}

func TestSnapshotRejectsNonTextFields(t *testing.T) {
	cfg, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Endpoints[0].Name = string([]byte{0xff})
	if _, _, err := PrepareSnapshot(cfg); err == nil {
		t.Fatal("invalid display name accepted")
	}
	cfg.Endpoints[0].Name = "Desk"
	cfg.Database = string([]byte{0xff})
	if _, _, err := PrepareSnapshot(cfg); err == nil {
		t.Fatal("invalid database name accepted")
	}
}
