package monitor

import (
	"errors"
	"math"
	"strings"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/provider"
)

func (o *Observation) setQuote(q model.Quote) {
	// A rejected quote may still carry a stale price for display. Never let
	// unencodable values from one feed break the status of every symbol.
	if !finite(q.Price) || !finite(q.Bid) || !finite(q.Ask) || q.Time.Year() < 0 || q.Time.Year() > 9999 {
		return
	}
	o.Price, o.QuoteTime, o.Feed = q.Price, q.Time, q.Feed
	o.Bid, o.Ask, o.Phase, o.TradingStatus = q.Bid, q.Ask, q.Phase, q.TradingStatus
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

func valid(q model.Quote, r model.Rule, now time.Time) bool {
	if q.Feed == model.BinanceStockMidpointFeed && (q.Time.After(now) || now.Sub(q.Time) > provider.StockQuoteMaxAge) {
		return false
	}
	return (q.Feed != model.BinanceStockMidpointFeed || validStockMidpoint(q)) &&
		currentQuote(q, r.Market, r.Symbol, now) && now.Sub(q.Time) <= r.MaxPriceAge
}

func currentQuote(q model.Quote, market, symbol string, now time.Time) bool {
	return q.Market == market && q.Symbol == symbol && q.Feed != "" &&
		q.Price > 0 && !math.IsInf(q.Price, 0) && !q.Time.IsZero() && !q.Time.After(now.Add(5*time.Second))
}

func stockSample(q model.Quote, err error) bool {
	return q.Feed == model.BinanceStockMidpointFeed || errors.Is(err, provider.ErrStreamDisconnected) || errors.Is(err, provider.ErrMarketHalted)
}

func validStockMidpoint(q model.Quote) bool {
	_, ok := q.StockSpreadPercent()
	return ok
}

const wideSpreadDetail = "stock bid-ask spread above limit; display only, alerts suspended"

func (o *Observation) rejectWideSpread(q model.Quote) bool {
	if q.Feed != model.BinanceStockMidpointFeed {
		return false
	}
	spread, ok := q.StockSpreadPercent()
	if !ok || !model.StockSpreadExceedsLimit(spread) {
		return false
	}
	o.Status, o.Detail, o.SpreadLimit = "wide_spread", wideSpreadDetail, model.MaxStockSpreadPercent
	return true
}

// Preserve a verified last midpoint for display when trading is suspended.
func (o *Observation) stockSuspended(q model.Quote, err error, now time.Time) bool {
	if q.Feed == model.BinanceStockMidpointFeed && validStockMidpoint(q) &&
		q.Market == o.Market && q.Symbol == o.Symbol && !q.Time.IsZero() && !q.Time.After(now) {
		o.setQuote(q)
	}
	if status, detail := stockUnavailable(q, err); status != "" {
		o.Status, o.Detail = status, detail
		return true
	}
	return false
}

func stockUnavailable(q model.Quote, err error) (string, string) {
	switch {
	case errors.Is(err, provider.ErrStreamDisconnected):
		return "disconnected", "stock quote stream disconnected; last verified price is unavailable for alerts"
	case errors.Is(err, provider.ErrMarketHalted):
		return "market_halted", "stock trading halted; alerts suspended"
	case errors.Is(err, provider.ErrMarketClosed):
		return "market_closed", "stock market phase is closed; alerts suspended"
	case err != nil:
		return "unavailable", "stock quote unavailable; alerts suspended"
	case strings.EqualFold(q.Phase, "C"):
		return "market_closed", "stock market phase is closed; alerts suspended"
	case q.TradingStatus != "" && !strings.EqualFold(q.TradingStatus, "TRADING_RESUMED") && !strings.EqualFold(q.TradingStatus, "SHORT_SALE_RESTRICTED"):
		return "market_halted", "stock trading halted or unavailable; alerts suspended"
	}
	return "", ""
}
