package runtime

import (
	"context"
	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/monitor"
	"marketwatch/internal/provider"
	"net/http"
	"reflect"
	"time"
)

// ConfigWatchlist includes observation-only symbols and supports legacy rules.
func ConfigWatchlist(cfg config.Config) []monitor.WatchSymbol {
	list := []monitor.WatchSymbol{}
	seen := map[monitor.WatchSymbol]bool{}
	add := func(market, symbol string) {
		w := monitor.WatchSymbol{Market: market, Symbol: symbol}
		if !seen[w] {
			seen[w] = true
			list = append(list, w)
		}
	}
	if cfg.Markets != nil {
		for _, s := range cfg.Markets.Binance.Symbols {
			add("binance", s)
		}
		for _, s := range cfg.Markets.Alpaca.Symbols {
			add("alpaca", s)
		}
	} else {
		for _, r := range cfg.Rules {
			add(r.Market, r.Symbol)
		}
	}
	return list
}

type missingCredentialFeed struct{}

func (missingCredentialFeed) Latest(context.Context, string) (model.Quote, error) {
	return model.Quote{}, provider.ErrCredentialsMissing
}
func (missingCredentialFeed) Anchor(context.Context, string, time.Time, time.Duration) (model.Quote, error) {
	return model.Quote{}, provider.ErrCredentialsMissing
}

// FeedRunner is implemented by network feeds whose lifetime belongs to a generation.
type FeedRunner interface{ Run(context.Context) error }

// RunnableFeeds collects shared pointer instances once without starting them.
func RunnableFeeds(groups ...map[string]monitor.Feed) []FeedRunner {
	runners := []FeedRunner{}
	seen := map[monitor.Feed]bool{}
	for _, group := range groups {
		for _, feed := range group {
			runner, ok := feed.(FeedRunner)
			if !ok {
				continue
			}
			if reflect.TypeOf(feed).Comparable() {
				if seen[feed] {
					continue
				}
				seen[feed] = true
			}
			runners = append(runners, runner)
		}
	}
	return runners
}

// BuildFeeds keeps public reference data out of the alert feeds.
func BuildFeeds(cfg config.Config, client *http.Client, lookup func(string) string) (map[string]monitor.Feed, map[string]monitor.Feed) {
	cfg = config.WithProviderDefaults(cfg)
	alerts := map[string]monitor.Feed{}
	observations := map[string]monitor.Feed{}
	for _, w := range ConfigWatchlist(cfg) {
		if observations[w.Market] != nil {
			continue
		}
		switch w.Market {
		case "binance":
			f := provider.NewBinance(cfg.Binance.BaseURL, client)
			alerts[w.Market] = f
			observations[w.Market] = f
		case "alpaca":
			if cfg.EquitySource == "binance_stocks" {
				symbols := []string{}
				for _, stock := range ConfigWatchlist(cfg) {
					if stock.Market == "alpaca" {
						symbols = append(symbols, stock.Symbol)
					}
				}
				f := provider.NewBinanceStocks(cfg.Binance.StocksWSURL, symbols)
				alerts[w.Market], observations[w.Market] = f, f
				continue
			}
			if cfg.EquitySource == "binance_futures" {
				f := provider.NewBinanceEquity(cfg.Binance.FuturesURL, client)
				alerts[w.Market] = f
				observations[w.Market] = f
				continue
			}
			key, secret := lookup(cfg.Alpaca.KeyEnv), lookup(cfg.Alpaca.SecretEnv)
			if key == "" || secret == "" {
				alerts[w.Market] = missingCredentialFeed{}
				observations[w.Market] = provider.NewYahooObservation(client)
			} else {
				f := provider.NewAlpaca(cfg.Alpaca.DataURL, cfg.Alpaca.TradingURL, key, secret, cfg.Alpaca.Feed, client)
				alerts[w.Market] = f
				observations[w.Market] = f
			}
		}
	}
	return alerts, observations
}
