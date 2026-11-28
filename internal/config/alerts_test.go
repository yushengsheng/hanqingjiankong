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
    strategies: []
  alpaca:
    symbols: [AAPL]
    strategies: []
endpoints:
  - id: desk
    name: 原有通知 Desk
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
		"dangling target":         strings.Replace(symbolAlertsYAML, "webhook_id: desk", "webhook_id: missing", 1),
		"unobserved":              strings.Replace(symbolAlertsYAML, "symbol: BTCUSDT", "symbol: SOLUSDT", 1),
		"missing markets":         "alerts: []\nendpoints: []\n",
		"mixed groups":            strings.Replace(symbolAlertsYAML, "strategies: []", "strategies: [{id: old, window: 1h, threshold_percent: 5, direction: up}]", 1),
		"duplicate symbol":        symbolAlertsYAML + "  - market: binance\n    symbol: BTCUSDT\n    strategies: []\n",
		"duplicate condition":     symbolAlertsYAML + "      - id: rise\n        window: 1h\n        threshold_percent: 2\n        direction: up\n        webhook_id: desk\n",
		"invalid parameter":       strings.Replace(symbolAlertsYAML, "threshold_percent: 5", "threshold_percent: 0", 1),
		"secret reuse":            strings.Replace(symbolAlertsYAML, "DESK_HEADERS", "DESK_URL", 1),
		"alpaca secret collision": strings.Replace(symbolAlertsYAML, "DESK_URL", "ALPACA_API_KEY", 1),
		"empty endpoint name":     strings.Replace(symbolAlertsYAML, "原有通知 Desk", "\"  \"", 1),
		"invalid endpoint ID":     strings.Replace(symbolAlertsYAML, "id: desk", "id: ../desk", 1),
		"invalid env":             strings.Replace(symbolAlertsYAML, "DESK_URL", "secret-value", 1),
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
	alerts := append([]SymbolAlert(nil), (*base.Alerts)...)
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
	(*got.Alerts)[0].Strategies[0].Threshold = 99
	if base.Markets.Binance.Symbols[0] != "BTCUSDT" || base.Endpoints[0].Name != "原有通知 Desk" || (*base.Alerts)[0].Strategies[0].Threshold != 5 || alerts[0].Strategies[0].Threshold != 5 {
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
	(*got.Alerts)[0].Strategies[0].Threshold = 99
	got.Endpoints[0].Name = "changed"
	if (*base.Alerts)[0].Strategies[0].Threshold != 5 || base.Endpoints[0].Name != "原有通知 Desk" {
		t.Fatal("WithMarkets aliases modern alerts or endpoints")
	}
}

func TestUpgradeToSymbolAlertsClearsLegacyOnlyAndPreservesSecretNames(t *testing.T) {
	for _, text := range []string{minimalYAML, groupedYAML} {
		base, err := Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		base.Webhook.URLEnv = "Legacy_Url"
		base.Webhook.HeadersEnv = "Legacy_Headers"
		got, err := UpgradeToSymbolAlerts(base)
		if err != nil {
			t.Fatal(err)
		}
		if got.Alerts == nil || len(*got.Alerts) != 0 || len(got.Rules) != 0 || got.Markets == nil || len(got.Markets.Binance.Strategies) != 0 || len(got.Markets.Alpaca.Strategies) != 0 {
			t.Fatal("upgrade retained legacy conditions")
		}
		if len(got.Markets.Binance.Symbols) != 2 && len(got.Markets.Binance.Symbols) != 1 {
			t.Fatal("upgrade lost observation symbols")
		}
		if got.PollInterval != base.PollInterval || got.Webhook != base.Webhook || got.DryRun != base.DryRun || got.Alpaca != base.Alpaca || len(got.Endpoints) != 1 || got.Endpoints[0] != (Endpoint{ID: "default", Name: "原有通知", URLEnv: "Legacy_Url", HeadersEnv: "Legacy_Headers"}) {
			t.Fatal("upgrade changed runtime or secret names")
		}
		data, err := Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(data), "alerts: []") {
			t.Fatal("empty modern authority omitted")
		}
		if restored, err := Parse(data); err != nil || restored.Alerts == nil || len(*restored.Alerts) != 0 {
			t.Fatalf("roundtrip lost empty modern authority: %v", err)
		}
		if len(base.Rules) == 0 {
			t.Fatal("upgrade mutated input")
		}
	}
	modern, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	got, err := UpgradeToSymbolAlerts(modern)
	if err != nil || !reflect.DeepEqual(got, modern) {
		t.Fatalf("upgrade rewrote modern conditions: %v", err)
	}
}

func TestEndpointMetadataSurvivesLegacyExport(t *testing.T) {
	cfg, err := Parse([]byte(minimalYAML))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Endpoints = []Endpoint{{ID: "default", Name: "原有通知", URLEnv: cfg.Webhook.URLEnv, HeadersEnv: cfg.Webhook.HeadersEnv}}
	data, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(data)
	if err != nil || !reflect.DeepEqual(cfg.Endpoints, again.Endpoints) {
		t.Fatalf("legacy exporter lost named endpoints: %v", err)
	}
	cfg.Endpoints[0].HeadersEnv = cfg.Endpoints[0].URLEnv
	if _, err := Marshal(cfg); err == nil {
		t.Fatal("legacy exporter accepted reused endpoint secrets")
	}
}

func TestSymbolAlertIDsRemainStableAcrossEditsAndDestinations(t *testing.T) {
	base, err := Parse([]byte(symbolAlertsYAML))
	if err != nil {
		t.Fatal(err)
	}
	alerts := append([]SymbolAlert{}, (*base.Alerts)...)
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
	grouped, err := Grouped(got)
	if err != nil || !reflect.DeepEqual(got, grouped) {
		t.Fatalf("Grouped overwrote authoritative alerts: %v", err)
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
		cfg.Rules[0].WebhookID = id
		if err := cfg.validateRules(); err == nil {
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
	if _, err := Grouped(cfg); err == nil {
		t.Fatal("Grouped discarded modern alerts without markets")
	}
}

func TestSymbolAlertsStrictTypesAndLimits(t *testing.T) {
	for name, text := range map[string]string{
		"null alerts":            strings.Replace(symbolAlertsYAML, "alerts:\n  - market: binance", "alerts: null\nignored:\n  - market: binance", 1),
		"null endpoints":         strings.Replace(symbolAlertsYAML, "endpoints:\n  - id: desk", "endpoints: null\nignored:\n  - id: desk", 1),
		"numeric target":         strings.Replace(symbolAlertsYAML, "webhook_id: desk", "webhook_id: 42", 1),
		"numeric name":           strings.Replace(symbolAlertsYAML, "name: 原有通知 Desk", "name: 42", 1),
		"unknown condition key":  strings.Replace(symbolAlertsYAML, "webhook_id: desk", "webhook_id: desk\n        bogus: x", 1),
		"long name":              strings.Replace(symbolAlertsYAML, "原有通知 Desk", strings.Repeat("名", 81), 1),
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
	a := (*base.Alerts)[0]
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
	base.Alerts = &empty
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
