package config

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/model"
)

const groupedYAML = `markets:
  binance:
    symbols: [BTCUSDT, ETHUSDT]
    strategies:
      - id: short
        window: 1h
        threshold_percent: 5
        direction: both
      - id: week
        window: 7d
        threshold_percent: 10
        direction: up
  alpaca:
    symbols: [AAPL]
    strategies:
      - id: stock
        window: 1d
        threshold_percent: 2
        direction: down
`

func TestGroupedLegacyUnionIsMarketLocalAndDeduplicatesParameters(t *testing.T) {
	base, err := Parse([]byte(minimalYAML))
	if err != nil {
		t.Fatal(err)
	}
	one := base.Rules[0]
	two := one
	two.ID = "eth"
	two.Symbol = "ETHUSDT"
	two.Threshold = 10
	duplicate := one
	duplicate.ID = "duplicate"
	duplicate.Symbol = "ETHUSDT"
	stock := one
	stock.ID = "stock"
	stock.Market = "alpaca"
	stock.Symbol = "AAPL"
	stock.Threshold = 2
	base.Rules = append(base.Rules, two, duplicate, stock)
	before := append([]model.Rule(nil), base.Rules...)
	got, err := Grouped(base)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, base.Rules) {
		t.Fatal("Grouped modified source rules")
	}
	if got.Markets == nil {
		t.Fatal("legacy config was not grouped")
	}
	if !reflect.DeepEqual(got.Markets.Binance.Symbols, []string{"BTCUSDT", "ETHUSDT"}) || !reflect.DeepEqual(got.Markets.Alpaca.Symbols, []string{"AAPL"}) || len(got.Markets.Binance.Strategies) != 2 || len(got.Markets.Alpaca.Strategies) != 1 || len(got.Rules) != 5 {
		t.Fatalf("incorrect legacy union: %+v", got.Markets)
	}
	for _, r := range got.Rules {
		if r.Market == "alpaca" && r.Threshold != 2 || r.Market == "binance" && r.Threshold == 2 {
			t.Fatalf("cross-market strategy contamination: %+v", r)
		}
	}
	base.Rules[0].ID = "renamed"
	base.Rules[0], base.Rules[1] = base.Rules[1], base.Rules[0]
	again, err := Grouped(base)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[float64]string{}
	for _, s := range got.Markets.Binance.Strategies {
		ids[s.Threshold] = s.ID
	}
	for _, s := range again.Markets.Binance.Strategies {
		if ids[s.Threshold] != s.ID {
			t.Fatal("migration strategy ID depends on legacy rule ID or order")
		}
	}
	normalized, err := Grouped(got)
	if err != nil || !reflect.DeepEqual(normalized, got) {
		t.Fatalf("Grouped is not idempotent: %v", err)
	}
	normalized.Markets.Binance.Symbols[0] = "SOLUSDT"
	normalized.Rules[0].Threshold = 100
	if got.Markets.Binance.Symbols[0] != "BTCUSDT" || got.Rules[0].Threshold != 5 {
		t.Fatal("Grouped aliases source slices")
	}
}

func TestGroupedMarshalRoundTripUsesMarketsOnly(t *testing.T) {
	for _, text := range []string{groupedYAML, "markets: {}\n", "markets:\n  alpaca:\n    strategies:\n      - id: future\n        window: 1d\n        threshold_percent: 2\n        direction: down\n        cooldown: 0s\n        reset_ratio: 0.4\n        anchor_tolerance: 1h\n        max_price_age: 30s\n"} {
		cfg, err := Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		data, err := Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "\nrules:") || !strings.Contains(string(data), "\nmarkets:") {
			t.Fatalf("grouped schema lost or includes flat rules:\n%s", data)
		}
		again, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(cfg, again) {
			t.Fatalf("grouped roundtrip changed config:\n%+v\n%+v", cfg, again)
		}
		// Markets is authoritative when callers have an outdated runtime expansion.
		cfg.Rules = nil
		data, err = Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		rebuilt, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(rebuilt, again) {
			t.Fatal("Marshal used stale runtime rules instead of markets")
		}
	}
}

func TestGroupedYAMLStaysStrict(t *testing.T) {
	for name, text := range map[string]string{
		"null markets":           "markets: null\n",
		"unknown market":         "markets:\n  kraken: {}\n",
		"unknown group field":    "markets:\n  binance:\n    symbol: BTCUSDT\n",
		"unknown strategy field": strings.Replace(groupedYAML, "id: short", "id: short\n        market: binance", 1),
		"numeric symbol":         strings.Replace(groupedYAML, "[BTCUSDT, ETHUSDT]", "[123]", 1),
		"null symbols":           strings.Replace(groupedYAML, "[BTCUSDT, ETHUSDT]", "null", 1),
		"null strategy default":  strings.Replace(groupedYAML, "id: short", "id: short\n        cooldown: null", 1),
		"numeric duration":       strings.Replace(groupedYAML, "window: 1h", "window: 60", 1),
		"duplicate symbols":      strings.Replace(groupedYAML, "[BTCUSDT, ETHUSDT]", "[BTCUSDT, BTCUSDT]", 1),
		"duplicate strategy ID":  strings.Replace(groupedYAML, "id: week", "id: short", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(text)); err == nil {
				t.Fatal("accepted invalid grouped YAML")
			}
		})
	}
}

func TestGroupedLegacyUnionDistinguishesEveryParameter(t *testing.T) {
	base, err := Parse([]byte(minimalYAML))
	if err != nil {
		t.Fatal(err)
	}
	for i, edit := range []func(*model.Rule){
		func(r *model.Rule) { r.Window = 2 * time.Hour },
		func(r *model.Rule) { r.Threshold = 6 },
		func(r *model.Rule) { r.Direction = "up" },
		func(r *model.Rule) { r.Cooldown = 2 * time.Hour },
		func(r *model.Rule) { r.ResetRatio = 0.4 },
		func(r *model.Rule) { r.AnchorTolerance = time.Minute },
		func(r *model.Rule) { r.MaxPriceAge = time.Minute },
	} {
		r := base.Rules[0]
		r.ID = fmt.Sprintf("r%d", i)
		edit(&r)
		base.Rules = append(base.Rules, r)
	}
	got, err := Grouped(base)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Markets.Binance.Strategies) != 8 {
		t.Fatalf("lost distinct legacy parameters: %+v", got.Markets)
	}
	ids := map[string]bool{}
	for _, s := range got.Markets.Binance.Strategies {
		if !idPattern.MatchString(s.ID) || ids[s.ID] {
			t.Fatal("invalid or colliding generated strategy ID")
		}
		ids[s.ID] = true
	}
}

func TestGroupedRuleIDsSeparateMarketsAndStrategies(t *testing.T) {
	base, err := Parse([]byte(groupedYAML))
	if err != nil {
		t.Fatal(err)
	}
	s := base.Markets.Binance.Strategies[0]
	s.ID = strings.Repeat("x", 128)
	other := s
	other.ID = "different"
	g := MarketGroup{Symbols: []string{strings.Repeat("A", 32)}, Strategies: []Strategy{s, other}}
	got, err := WithMarkets(base, MarketsConfig{Binance: g, Alpaca: g})
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for _, r := range got.Rules {
		if ids[r.ID] || !idPattern.MatchString(r.ID) {
			t.Fatalf("colliding or invalid expanded ID: %q", r.ID)
		}
		ids[r.ID] = true
	}
}

func TestGroupedMarshalValidatesDirectMarketMutations(t *testing.T) {
	cfg, err := Parse([]byte(groupedYAML))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Markets.Binance.Strategies[0].Threshold = 0
	if _, err := Marshal(cfg); err == nil {
		t.Fatal("Marshal accepted invalid authoritative markets because old Rules were valid")
	}
}

func TestGroupedIdleStillValidatesRuntimeRetention(t *testing.T) {
	for _, prefix := range []string{"history_retention: 0s\n", "history_retention: -1d\n"} {
		if _, err := Parse([]byte(prefix + "markets: {}\n")); err == nil {
			t.Fatal("idle config accepted nonpositive history retention")
		}
	}
}

func TestGroupedRejectsMixedSchemasEvenEmptyRules(t *testing.T) {
	for _, text := range []string{groupedYAML + "rules: []\n", groupedYAML + minimalYAML} {
		if _, err := Parse([]byte(text)); err == nil {
			t.Fatal("accepted both rules and markets")
		}
	}
}

func TestGroupedParseMarketCrossProduct(t *testing.T) {
	cfg, err := Parse([]byte(groupedYAML))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Rules) != 5 {
		t.Fatalf("got %d expanded rules, want 5", len(cfg.Rules))
	}
	var got []string
	for _, r := range cfg.Rules {
		got = append(got, r.Market+"/"+r.Symbol+"/"+r.Window.String())
		if r.Cooldown != time.Hour || r.ResetRatio != 0.8 || r.AnchorTolerance != 2*time.Minute || r.MaxPriceAge != 2*time.Minute {
			t.Fatalf("strategy defaults differ from legacy rules: %+v", r)
		}
	}
	want := []string{"binance/BTCUSDT/1h0m0s", "binance/BTCUSDT/168h0m0s", "binance/ETHUSDT/1h0m0s", "binance/ETHUSDT/168h0m0s", "alpaca/AAPL/24h0m0s"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("market-local cross product = %v, want %v", got, want)
	}
}

func TestWithMarketsRebuildsRulesAndOwnsSlices(t *testing.T) {
	base, err := Parse([]byte(groupedYAML))
	if err != nil {
		t.Fatal(err)
	}
	markets := *base.Markets
	markets.Binance.Symbols = []string{"ETHUSDT", "BTCUSDT", "SOLUSDT"}
	markets.Binance.Strategies = append([]Strategy(nil), markets.Binance.Strategies...)
	markets.Binance.Strategies[0].Threshold = 8
	got, err := WithMarkets(base, markets)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Rules) != 7 || got.Rules[0].Threshold != 8 || got.Rules[2].Threshold != 8 || got.Rules[4].Threshold != 8 {
		t.Fatalf("strategies were not applied to whole new watchlist: %+v", got.Rules)
	}
	ids := map[string]string{}
	for _, r := range base.Rules {
		ids[r.Market+"/"+r.Symbol+"/"+r.Window.String()] = r.ID
	}
	for _, r := range got.Rules {
		if want, exists := ids[r.Market+"/"+r.Symbol+"/"+r.Window.String()]; exists && r.ID != want {
			t.Fatalf("ID changed on reorder, insertion or strategy parameter edit: %s != %s", r.ID, want)
		}
		if !idPattern.MatchString(r.ID) {
			t.Fatalf("unsafe or overlong expanded ID: %q", r.ID)
		}
	}
	markets.Binance.Symbols[0] = "CHANGED"
	markets.Binance.Strategies[0].Threshold = 99
	got.Markets.Alpaca.Symbols[0] = "MSFT"
	got.Rules[0].Threshold = 100
	if got.Markets.Binance.Symbols[0] != "ETHUSDT" || got.Markets.Binance.Strategies[0].Threshold != 8 || base.Markets.Alpaca.Symbols[0] != "AAPL" || base.Rules[0].Threshold != 5 {
		t.Fatal("WithMarkets aliases caller or base slices")
	}
}

func TestGroupedEmptyWatchlistsAreIdle(t *testing.T) {
	for _, text := range []string{"markets: {}\n", "markets:\n  binance:\n    symbols: []\n    strategies: []\n  alpaca:\n    symbols: []\n    strategies: []\n", "markets:\n  binance:\n    strategies:\n      - id: future\n        window: 7d\n        threshold_percent: 5\n        direction: up\n"} {
		cfg, err := Parse([]byte(text))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Markets == nil || len(cfg.Rules) != 0 {
			t.Fatalf("empty watchlists are not idle: %+v", cfg)
		}
		if _, err := WithMarkets(cfg, *cfg.Markets); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGroupedValidatesEveryTemplateParameterWithoutSymbols(t *testing.T) {
	base, err := Parse([]byte(groupedYAML))
	if err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Strategy){
		"empty id":           func(s *Strategy) { s.ID = "" },
		"unsafe id":          func(s *Strategy) { s.ID = "../bad" },
		"long id":            func(s *Strategy) { s.ID = strings.Repeat("x", 129) },
		"short window":       func(s *Strategy) { s.Window = 59 * time.Second },
		"long window":        func(s *Strategy) { s.Window = 31 * 24 * time.Hour },
		"zero threshold":     func(s *Strategy) { s.Threshold = 0 },
		"nan threshold":      func(s *Strategy) { s.Threshold = math.NaN() },
		"inf threshold":      func(s *Strategy) { s.Threshold = math.Inf(1) },
		"direction":          func(s *Strategy) { s.Direction = "sideways" },
		"zero reset":         func(s *Strategy) { s.ResetRatio = 0 },
		"one reset":          func(s *Strategy) { s.ResetRatio = 1 },
		"nan reset":          func(s *Strategy) { s.ResetRatio = math.NaN() },
		"negative cooldown":  func(s *Strategy) { s.Cooldown = -time.Second },
		"zero tolerance":     func(s *Strategy) { s.AnchorTolerance = 0 },
		"negative freshness": func(s *Strategy) { s.MaxPriceAge = -time.Second },
		"retention":          func(s *Strategy) { s.AnchorTolerance = base.HistoryRetention },
		"overflow retention": func(s *Strategy) { s.AnchorTolerance = time.Duration(math.MaxInt64) },
	}
	for name, edit := range cases {
		t.Run(name, func(t *testing.T) {
			s := base.Markets.Binance.Strategies[0]
			edit(&s)
			markets := MarketsConfig{Binance: MarketGroup{Strategies: []Strategy{s}}}
			if _, err := WithMarkets(base, markets); err == nil {
				t.Fatal("accepted invalid strategy in empty watchlist")
			}
		})
	}
	text := "markets:\n  alpaca:\n    strategies:\n      - id: template\n        window: 1h\n        threshold_percent: 0\n        direction: up\n"
	if _, err := Parse([]byte(text)); err == nil {
		t.Fatal("YAML accepted invalid idle strategy")
	}
}

func TestGroupedWatchlistValidationAndCaps(t *testing.T) {
	base, err := Parse([]byte(groupedYAML))
	if err != nil {
		t.Fatal(err)
	}
	s := base.Markets.Binance.Strategies[0]
	group := func(symbols, strategies int) MarketGroup {
		g := MarketGroup{}
		for i := 0; i < symbols; i++ {
			g.Symbols = append(g.Symbols, fmt.Sprintf("S%d", i))
		}
		for i := 0; i < strategies; i++ {
			next := s
			next.ID = fmt.Sprintf("s%d", i)
			g.Strategies = append(g.Strategies, next)
		}
		return g
	}
	for name, markets := range map[string]MarketsConfig{

		"too many symbols":     {Binance: group(101, 1)},
		"too many templates":   {Binance: group(0, 11)},
		"too many total rules": {Binance: group(50, 10), Alpaca: group(1, 1)},
		"duplicate symbols":    {Binance: MarketGroup{Symbols: []string{"BTCUSDT", "BTCUSDT"}, Strategies: []Strategy{s}}},
		"duplicate templates":  {Alpaca: MarketGroup{Strategies: []Strategy{s, s}}},
		"lowercase":            {Binance: MarketGroup{Symbols: []string{"btcusdt"}, Strategies: []Strategy{s}}},
		"overlong symbol":      {Binance: MarketGroup{Symbols: []string{strings.Repeat("A", 33)}, Strategies: []Strategy{s}}},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := WithMarkets(base, markets); err == nil {
				t.Fatal("accepted invalid market group")
			}
		})
	}
	for _, markets := range []MarketsConfig{{Binance: group(100, 5)}, {Binance: group(25, 10), Alpaca: group(25, 10)}, {Binance: group(0, 10), Alpaca: group(0, 10)}} {
		if _, err := WithMarkets(base, markets); err != nil {
			t.Fatalf("rejected valid boundary: %v", err)
		}
	}
}
