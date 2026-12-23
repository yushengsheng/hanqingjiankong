package webpanel

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/provider"
)

// Chart reads are restricted to the saved list. Neither source feeds prices back
// to the monitor, including when a closed market has only historical quotes.
func (p *Panel) equityHistory(w http.ResponseWriter, r *http.Request, cfg config.Config) {
	symbol := r.URL.Query().Get("symbol")
	if cfg.Markets == nil || !slices.Contains(cfg.Markets.Alpaca.Symbols, symbol) {
		reject(w, http.StatusBadRequest, "该标的不在美股自选")
		return
	}
	key := cfg.EquitySource + ":" + symbol
	if cfg.EquitySource == "binance_futures" {
		p.serveChart(w, r, key, 10*time.Minute, func(now time.Time) (marketHistory, error) {
			p.board.equityOnce.Do(func() {
				p.board.equity = provider.NewBinanceEquity(cfg.Binance.FuturesURL, &http.Client{Timeout: cfg.RequestTimeout})
			})
			prices, err := p.board.equity.Hourly(r.Context(), symbol, now)
			history := hourlyHistory(symbol, prices, now)
			history.Source = cfg.EquitySource
			return history, err
		})
		return
	}
	if cfg.EquitySource != "binance_stocks" || p.opt.StockChart == nil {
		reject(w, http.StatusServiceUnavailable, "股票历史暂不可用")
		return
	}
	key += ":" + strconv.FormatBool(cfg.DryRun)
	ttl := time.Minute
	if p.opt.StockMarket != nil {
		ttl = 5 * time.Minute
	}
	p.serveChart(w, r, key, ttl, func(now time.Time) (marketHistory, error) {
		ny, err := provider.NewYorkLocation()
		if err != nil {
			return marketHistory{}, err
		}
		local := now.In(ny)
		if p.opt.StockMarket != nil {
			ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
			daily, bars, session := p.opt.StockMarket(ctx, symbol, now)
			cancel()
			if history, ok := stockMarketHistory(symbol, local, daily, bars, session); ok {
				return history, nil
			}
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		samples, err := p.opt.StockChart(ctx, cfg, symbol, now)
		if err != nil {
			return marketHistory{}, err
		}
		history, err := stockHistory(symbol, samples)
		if len(history.Prices) > 0 && (history.UpdatedAt.Before(lastRegularDate(local)) || now.Sub(history.UpdatedAt) > time.Hour) {
			// A stale local midpoint cannot stand in for a subsequent session.
			history = marketHistory{Source: cfg.EquitySource, Symbol: symbol, Stale: true, Basis: "midpoint",
				Venue: "Binance", UpdatedAt: history.UpdatedAt, Prices: []float64{history.Prices[len(history.Prices)-1]}}
		}
		return history, err
	})
}

// A stock day starts at 20:00 New York time the preceding evening. Count
// observed sessions only, so closed weekends and holidays add no flat points.
func stockHistory(symbol string, samples []model.Quote) (marketHistory, error) {
	h := marketHistory{Source: "binance_stocks", Symbol: symbol, Prices: []float64{}}
	ny, err := provider.NewYorkLocation()
	if err != nil {
		return h, err
	}
	var starts []int
	var day time.Time
	for i, q := range samples {
		local := q.Time.In(ny)
		if local.Hour() >= 20 {
			local = local.AddDate(0, 0, 1)
		}
		if day.IsZero() || day.YearDay() != local.YearDay() {
			starts = append(starts, i)
			day = local
		}
	}
	if len(starts) == 0 {
		return h, nil
	}
	h.Days = min(len(starts), 5)
	first := starts[len(starts)-h.Days]
	today := starts[len(starts)-1]
	last := samples[len(samples)-1]
	h.UpdatedAt = last.Time.UTC()
	if today < len(samples)-1 {
		h.DayBase = samples[today].Price
	}
	if h.Days == 5 {
		h.WeekBase = samples[first].Price
	}
	target := last.Time.Add(-time.Hour)
	// Keep the first point and each half-hour's last observation. The store
	// also returns an exact hourly lookup, independent of the chart buckets.
	h.Prices = append(h.Prices, samples[first].Price)
	for i, q := range samples[first:] {
		if !q.Time.After(target) && target.Sub(q.Time) <= 5*time.Minute {
			h.HourBase = q.Price
		}
		next := first + i + 1
		if i > 0 && (next == len(samples) || !q.Time.Truncate(30*time.Minute).Equal(samples[next].Time.Truncate(30*time.Minute))) {
			h.Prices = append(h.Prices, q.Price)
		}
	}
	return h, nil
}
