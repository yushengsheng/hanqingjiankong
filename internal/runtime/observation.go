package runtime

import (
	"context"
	"net/http"

	"marketwatch/internal/config"
	"marketwatch/internal/monitor"
	"marketwatch/internal/provider"
)

// ConfigWatchlist includes observation-only symbols.
func ConfigWatchlist(cfg config.Config) []monitor.WatchSymbol {
	if cfg.Markets == nil {
		return nil
	}
	m := cfg.Markets
	list := make([]monitor.WatchSymbol, 0, len(m.Binance.Symbols)+len(m.Alpaca.Symbols))
	for _, symbol := range m.Binance.Symbols {
		list = append(list, monitor.WatchSymbol{Market: "binance", Symbol: symbol})
	}
	for _, symbol := range m.Alpaca.Symbols {
		list = append(list, monitor.WatchSymbol{Market: "alpaca", Symbol: symbol})
	}
	return list
}

// FeedRunner is implemented by network feeds whose lifetime belongs to a generation.
type FeedRunner interface{ Run(context.Context) error }

func RunnableFeeds(feeds map[string]monitor.Feed) []FeedRunner {
	var runners []FeedRunner
	for _, feed := range feeds {
		if runner, ok := feed.(FeedRunner); ok {
			runners = append(runners, runner)
		}
	}
	return runners
}

// BuildFeeds shares the selected market sources between observation and alerts.
func BuildFeeds(cfg config.Config, client *http.Client) map[string]monitor.Feed {
	feeds := make(map[string]monitor.Feed, 2)
	if cfg.Markets == nil {
		return feeds
	}
	cfg = config.WithProviderDefaults(cfg)
	if len(cfg.Markets.Binance.Symbols) > 0 {
		feeds["binance"] = provider.NewBinance(cfg.Binance.BaseURL, client)
	}
	if symbols := cfg.Markets.Alpaca.Symbols; len(symbols) > 0 {
		switch cfg.EquitySource {
		case "binance_stocks":
			feeds["alpaca"] = provider.NewBinanceStocks(cfg.Binance.StocksWSURL, symbols)
		case "binance_futures":
			feeds["alpaca"] = provider.NewBinanceEquity(cfg.Binance.FuturesURL, client)
		}
	}
	return feeds
}
