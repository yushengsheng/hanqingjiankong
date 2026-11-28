package config

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"time"

	"marketwatch/internal/model"
)

// MarketsConfig keeps each market's watchlist and shared strategies independent.
type MarketsConfig struct {
	Binance MarketGroup
	Alpaca  MarketGroup
}

// MarketGroup applies every strategy to every symbol in this market only.
type MarketGroup struct {
	Symbols    []string
	Strategies []Strategy
}

// Strategy contains reusable condition parameters; each rule has independent state.
type Strategy struct {
	ID              string
	Window          time.Duration
	Threshold       float64
	Direction       string
	Cooldown        time.Duration
	ResetRatio      float64
	AnchorTolerance time.Duration
	MaxPriceAge     time.Duration
}

// WithMarkets returns a validated independent configuration with expanded rules.
func WithMarkets(base Config, markets MarketsConfig) (Config, error) {
	base = WithProviderDefaults(base)
	if err := base.validateRuntime(); err != nil {
		return Config{}, err
	}
	clone := func(g MarketGroup) MarketGroup {
		return MarketGroup{Symbols: append([]string{}, g.Symbols...), Strategies: append([]Strategy{}, g.Strategies...)}
	}
	markets = MarketsConfig{Binance: clone(markets.Binance), Alpaca: clone(markets.Alpaca)}
	total := 0
	for _, entry := range []struct {
		name  string
		group MarketGroup
	}{{"binance", markets.Binance}, {"alpaca", markets.Alpaca}} {
		prefix := "markets." + entry.name
		if len(entry.group.Symbols) > 100 {
			return Config{}, fmt.Errorf("%s.symbols must contain at most 100 symbols", prefix)
		}
		if len(entry.group.Strategies) > 10 {
			return Config{}, fmt.Errorf("%s.strategies must contain at most 10 strategies", prefix)
		}
		symbols := make(map[string]bool, len(entry.group.Symbols))
		for i, symbol := range entry.group.Symbols {
			if !symbolPattern.MatchString(symbol) {
				return Config{}, fmt.Errorf("%s.symbols[%d] must be an uppercase ASCII symbol of 1..32 characters", prefix, i)
			}
			if symbols[symbol] {
				return Config{}, fmt.Errorf("%s.symbols[%d] must be unique", prefix, i)
			}
			symbols[symbol] = true
		}
		ids := make(map[string]bool, len(entry.group.Strategies))
		for i, strategy := range entry.group.Strategies {
			if ids[strategy.ID] {
				return Config{}, fmt.Errorf("%s.strategies[%d].id must be unique within the market", prefix, i)
			}
			ids[strategy.ID] = true
			r := strategy.rule(entry.name, "TEMPLATE")
			r.ID = strategy.ID
			check := base
			check.Rules = []model.Rule{r}
			if err := check.validateRules(); err != nil {
				return Config{}, fmt.Errorf("%s", strings.ReplaceAll(err.Error(), "rules[0]", fmt.Sprintf("%s.strategies[%d]", prefix, i)))
			}
		}
		total += len(entry.group.Symbols) * len(entry.group.Strategies)
	}
	if total > 500 {
		return Config{}, fmt.Errorf("markets must expand to at most 500 rules")
	}
	base.Markets = &markets
	base.Rules = expandMarkets(markets)
	if base.Alerts != nil {
		if err := validateSymbolAlerts(base, *base.Alerts, base.Endpoints); err != nil {
			return Config{}, err
		}
		owned := make([]SymbolAlert, 0, len(*base.Alerts))
		for _, a := range *base.Alerts {
			a.Strategies = append([]AlertStrategy{}, a.Strategies...)
			owned = append(owned, a)
		}
		base.Alerts = &owned
		base.Endpoints = append([]Endpoint(nil), base.Endpoints...)
		base.Rules = expandAlerts(*base.Alerts)
	}
	if len(base.Templates) > 0 {
		if err := ValidateTemplates(base, base.Templates, base.Endpoints); err != nil {
			return Config{}, err
		}
		base.Templates = append([]AlertTemplate(nil), base.Templates...)
	}
	if base.Extreme != nil {
		ext := *base.Extreme
		base.Extreme = &ext
	}
	if err := base.validateRules(); err != nil {
		return Config{}, err
	}
	return base, nil
}

// Grouped migrates legacy rules to market-local union strategies without mutation.
func Grouped(base Config) (Config, error) {
	base = WithProviderDefaults(base)
	if base.Alerts != nil && base.Markets == nil {
		return Config{}, fmt.Errorf("alerts require markets observation lists")
	}
	if base.Markets != nil {
		return WithMarkets(base, *base.Markets)
	}
	if err := base.validateRuntime(); err != nil {
		return Config{}, err
	}
	if err := base.validateRules(); err != nil {
		return Config{}, err
	}
	markets := MarketsConfig{}
	seenSymbols := map[string]map[string]bool{"binance": {}, "alpaca": {}}
	seenStrategies := map[string]map[Strategy]bool{"binance": {}, "alpaca": {}}
	for _, rule := range base.Rules {
		group := &markets.Binance
		if rule.Market == "alpaca" {
			group = &markets.Alpaca
		}
		if !seenSymbols[rule.Market][rule.Symbol] {
			group.Symbols = append(group.Symbols, rule.Symbol)
			seenSymbols[rule.Market][rule.Symbol] = true
		}
		strategy := strategyFromRule(rule)
		strategy.ID = ""
		if !seenStrategies[rule.Market][strategy] {
			seenStrategies[rule.Market][strategy] = true
			// Struct formatting lists every parameter in a fixed order, without IDs.
			strategy.ID = fmt.Sprintf("s-%x", sha256.Sum256([]byte(fmt.Sprintf("%s/%#v", rule.Market, strategy))))
			group.Strategies = append(group.Strategies, strategy)
		}
	}
	return WithMarkets(base, markets)
}

type yamlMarkets struct {
	Binance yamlMarketGroup `yaml:"binance"`
	Alpaca  yamlMarketGroup `yaml:"alpaca"`
}

type yamlMarketGroup struct {
	Symbols    []string       `yaml:"symbols"`
	Strategies []yamlStrategy `yaml:"strategies"`
}

type yamlStrategy struct {
	ID              string    `yaml:"id"`
	Window          duration  `yaml:"window"`
	Threshold       float64   `yaml:"threshold_percent"`
	Direction       string    `yaml:"direction"`
	Cooldown        *duration `yaml:"cooldown"`
	ResetRatio      *float64  `yaml:"reset_ratio"`
	AnchorTolerance *duration `yaml:"anchor_tolerance"`
	MaxPriceAge     *duration `yaml:"max_price_age"`
}

func (r yamlRule) rule() model.Rule {
	rule := model.Rule{ID: r.ID, Market: r.Market, Symbol: r.Symbol, Window: time.Duration(r.Window), Threshold: r.Threshold, Direction: r.Direction, Cooldown: time.Hour, ResetRatio: 0.8, AnchorTolerance: 2 * time.Minute, MaxPriceAge: 2 * time.Minute}
	if r.Cooldown != nil {
		rule.Cooldown = time.Duration(*r.Cooldown)
	}
	if r.ResetRatio != nil {
		rule.ResetRatio = *r.ResetRatio
	}
	if r.AnchorTolerance != nil {
		rule.AnchorTolerance = time.Duration(*r.AnchorTolerance)
	}
	if r.MaxPriceAge != nil {
		rule.MaxPriceAge = time.Duration(*r.MaxPriceAge)
	}
	return rule
}

func strategyFromRule(r model.Rule) Strategy {
	return Strategy{ID: r.ID, Window: r.Window, Threshold: r.Threshold, Direction: r.Direction, Cooldown: r.Cooldown, ResetRatio: r.ResetRatio, AnchorTolerance: r.AnchorTolerance, MaxPriceAge: r.MaxPriceAge}
}

func (g yamlMarketGroup) group() MarketGroup {
	result := MarketGroup{Symbols: g.Symbols}
	for _, s := range g.Strategies {
		r := yamlRule{ID: s.ID, Window: s.Window, Threshold: s.Threshold, Direction: s.Direction, Cooldown: s.Cooldown, ResetRatio: s.ResetRatio, AnchorTolerance: s.AnchorTolerance, MaxPriceAge: s.MaxPriceAge}.rule()
		result.Strategies = append(result.Strategies, strategyFromRule(r))
	}
	return result
}

func (s Strategy) rule(market, symbol string) model.Rule {
	// Separators are outside the accepted identifier alphabet, avoiding ambiguity.
	id := fmt.Sprintf("g-%x", sha256.Sum256([]byte(market+"\x00"+symbol+"\x00"+s.ID)))
	return model.Rule{ID: id, Market: market, Symbol: symbol, Window: s.Window, Threshold: s.Threshold, Direction: s.Direction, Cooldown: s.Cooldown, ResetRatio: s.ResetRatio, AnchorTolerance: s.AnchorTolerance, MaxPriceAge: s.MaxPriceAge}
}

func groupYAML(g MarketGroup) yamlMarketGroup {
	raw := yamlMarketGroup{Symbols: g.Symbols, Strategies: []yamlStrategy{}}
	for _, s := range g.Strategies {
		cd, at, ma, rr := duration(s.Cooldown), duration(s.AnchorTolerance), duration(s.MaxPriceAge), s.ResetRatio
		raw.Strategies = append(raw.Strategies, yamlStrategy{ID: s.ID, Window: duration(s.Window), Threshold: s.Threshold, Direction: s.Direction, Cooldown: &cd, ResetRatio: &rr, AnchorTolerance: &at, MaxPriceAge: &ma})
	}
	return raw
}

func expandMarkets(markets MarketsConfig) []model.Rule {
	var rules []model.Rule
	for _, entry := range []struct {
		market string
		group  MarketGroup
	}{{"binance", markets.Binance}, {"alpaca", markets.Alpaca}} {
		for _, symbol := range entry.group.Symbols {
			for _, strategy := range entry.group.Strategies {
				rules = append(rules, strategy.rule(entry.market, symbol))
			}
		}
	}
	return rules
}
