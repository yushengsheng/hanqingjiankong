package monitor

import (
	"context"
	"errors"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/provider"
)

type WatchSymbol struct {
	Market string `json:"market"`
	Symbol string `json:"symbol"`
}

type Observation struct {
	Bid           float64   `json:"bid,omitempty"`
	Ask           float64   `json:"ask,omitempty"`
	SpreadLimit   float64   `json:"spread_limit_percent,omitempty"`
	Phase         string    `json:"phase,omitempty"`
	TradingStatus string    `json:"trading_status,omitempty"`
	Market        string    `json:"market"`
	Symbol        string    `json:"symbol"`
	Status        string    `json:"status"`
	Price         float64   `json:"price,omitempty"`
	QuoteTime     time.Time `json:"quote_time"`
	Feed          string    `json:"feed,omitempty"`
	Detail        string    `json:"detail,omitempty"`
}

// Observe fetches latest prices only. It never reads or changes alert state.
func (m *Monitor) Observe(ctx context.Context, now time.Time) []Observation {
	return m.observe(ctx, now, nil)
}

func (m *Monitor) observe(ctx context.Context, now time.Time, quotes roundQuotes) []Observation {
	results := make([]Observation, 0, len(m.opt.Watchlist))
	seen := map[WatchSymbol]bool{}
	for _, watch := range m.opt.Watchlist {
		if seen[watch] {
			continue
		}
		seen[watch] = true
		results = append(results, m.observeOne(ctx, now, watch, quotes[watch]))
	}
	return results
}

func (m *Monitor) observeOne(ctx context.Context, now time.Time, watch WatchSymbol, item *sample) Observation {
	result := Observation{Market: watch.Market, Symbol: watch.Symbol, Status: "unavailable"}
	feed := m.opt.Feeds[watch.Market]
	if feed == nil {
		result.Detail = "observation provider unavailable"
		return result
	}
	var q model.Quote
	var err error
	if item.usableForDisplay(now) {
		q = item.q
	} else {
		q, err = m.latest(ctx, watch)
	}
	if stockSample(q, err) {
		checkedAt := checkedTime(now)
		if result.stockSuspended(q, err, checkedAt) {
			return result
		}
		if !validStockMidpoint(q) {
			result.Detail = "invalid stock midpoint quote"
			return result
		}
		if q.Time.IsZero() || q.Time.After(checkedAt) {
			result.Detail = "invalid stock quote timestamp"
			return result
		}
		if checkedAt.Sub(q.Time) > provider.StockQuoteMaxAge {
			result.Status, result.Detail = "stale", "invalid, future or stale stock midpoint quote"
			return result
		}
	}
	if err != nil {
		result.Detail = "market data request unavailable; check network and feed access"
		if errors.Is(err, provider.ErrMarketClosed) {
			result.Status = "market_closed"
			result.Detail = "market regular session is closed"
		}
		return result
	}
	checkedAt := checkedTime(now)
	if !currentQuote(q, watch.Market, watch.Symbol, checkedAt) {
		result.Detail = "invalid observation quote"
		return result
	}
	if result.rejectWideSpread(q) {
		return result
	}
	result.setQuote(q)
	result.Status = "watching"
	if checkedAt.Sub(q.Time) > maxObservationAge {
		result.Status = "stale"
		result.Detail = "latest quote is stale"
	}
	if q.Feed == model.BinanceStockMidpointFeed && result.Status == "watching" {
		// The stream was sampled again. Only an identical, committed quote needs no write.
		if item != nil && item.persisted && item.q == q {
			return result
		}
		if err := m.opt.Store.PutQuotes(ctx, []model.Quote{q}); err != nil {
			result.Status, result.Detail = "storage_error", "price storage failed"
		}
	}
	return result
}
