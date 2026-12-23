package config

import (
	"fmt"
	"slices"
)

// MarketsConfig only controls observation. Alerts opt individual symbols in.
type MarketsConfig struct {
	Binance MarketGroup `yaml:"binance"`
	Alpaca  MarketGroup `yaml:"alpaca"` // Stable market key for US equities.
}

type MarketGroup struct {
	Symbols []string `yaml:"symbols"`
}

// WithMarkets validates and owns a complete snapshot. Rules are derived solely
// from unpaused symbol alerts, never from the watchlist itself.
func WithMarkets(base Config, markets MarketsConfig) (Config, error) {
	base = WithProviderDefaults(base)
	if err := base.validateRuntime(); err != nil {
		return Config{}, err
	}
	endpoints, err := base.endpointIDs()
	if err != nil {
		return Config{}, err
	}
	observed := make(map[string]bool, len(markets.Binance.Symbols)+len(markets.Alpaca.Symbols))
	for _, entry := range []struct {
		name  string
		group *MarketGroup
	}{{"binance", &markets.Binance}, {"alpaca", &markets.Alpaca}} {
		symbols := entry.group.Symbols
		if len(symbols) > MaxSymbolsPerMarket {
			return Config{}, fmt.Errorf("markets.%s.symbols must contain at most %d symbols", entry.name, MaxSymbolsPerMarket)
		}
		for i, symbol := range symbols {
			if !symbolPattern.MatchString(symbol) {
				return Config{}, fmt.Errorf("markets.%s.symbols[%d] must be an uppercase ASCII symbol of 1..32 characters", entry.name, i)
			}
			key := entry.name + "/" + symbol
			if observed[key] {
				return Config{}, fmt.Errorf("markets.%s.symbols[%d] must be unique", entry.name, i)
			}
			observed[key] = true
		}
		entry.group.Symbols = append([]string{}, symbols...)
	}
	base.Markets = &markets
	if err := base.validateAlerts(observed, endpoints); err != nil {
		return Config{}, err
	}
	owned := make([]SymbolAlert, len(base.Alerts))
	for i, alert := range base.Alerts {
		alert.Strategies = append([]AlertStrategy{}, alert.Strategies...)
		owned[i] = alert
	}
	base.Alerts = owned
	base.Endpoints = append([]Endpoint(nil), base.Endpoints...)
	base.Templates = slices.Clone(base.Templates)
	for i, t := range base.Templates {
		base.Templates[i].Strategies = append([]AlertStrategy{}, t.Strategies...)
	}
	base.Rules = expandAlerts(owned)
	return base, nil
}
