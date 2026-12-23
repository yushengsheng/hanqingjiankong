package webpanel

import (
	"math"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/provider"
)

// All trade dates are New York calendar dates. A missing weekday (including
// an exchange holiday) is treated conservatively, never relabelled as today.
func stockDate(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func lastRegularDate(now time.Time) time.Time {
	day := stockDate(now)
	if now.Hour() < 16 {
		day = day.AddDate(0, 0, -1)
	}
	for day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
		day = day.AddDate(0, 0, -1)
	}
	return day
}

// Limit repeated provider requests overnight, without postponing the next open.
func stockCloseTTL(now time.Time, fallback time.Duration) time.Duration {
	ny, err := provider.NewYorkLocation()
	if err != nil {
		return fallback
	}
	local := now.In(ny)
	open := time.Date(local.Year(), local.Month(), local.Day(), 9, 30, 0, 0, ny)
	if local.Hour() >= 16 {
		open = open.AddDate(0, 0, 1)
	}
	for open.Weekday() == time.Saturday || open.Weekday() == time.Sunday {
		open = open.AddDate(0, 0, 1)
	}
	if open.After(local) {
		return min(open.Sub(local), 24*time.Hour)
	}
	return fallback
}

// Use dated unadjusted closes as the baseline. Intraday bar timestamps are
// the ends of completed intervals, never the time the page was refreshed.
func stockMarketHistory(symbol string, now time.Time, daily, bars []provider.StockBar, session model.StockSession) (marketHistory, bool) {
	h := marketHistory{Source: "binance_stocks", Symbol: symbol}
	location := now.Location()
	latestDay := lastRegularDate(now)
	var date time.Time
	var last float64
	if len(daily) > 0 {
		point := daily[len(daily)-1]
		date = stockDate(point.Time.In(location))
		last = point.Close
		h.Basis, h.Venue = "close", "StockAnalysis"
		h.UpdatedAt = point.Time.UTC()
	}
	if len(bars) > 0 {
		point := bars[len(bars)-1]
		end := point.Time.In(location)
		if day := stockDate(end); day.After(date) {
			date, last = day, point.Close
			h.UpdatedAt = point.Time.UTC()
			h.Basis, h.Venue = "delayed", "东方财富"
			if end.Hour() == 16 && end.Minute() == 0 {
				h.Basis = "close"
			}
		}
	}
	if date.IsZero() || date.Before(latestDay) {
		// The exchange snapshot has no trade date. Never attach a guessed
		// closing date, historical series or quote time to its indicative price.
		if session.Close > 0 && !session.ReceivedAt.IsZero() {
			h.Basis, h.Venue, h.UpdatedAt = "indicative", "Binance", session.ReceivedAt
			h.Prices = []float64{session.Close}
			return h, true
		}
		return marketHistory{}, false
	}
	h.TradeDate = date.Format(time.DateOnly)
	if h.Basis == "delayed" && (date.Before(stockDate(now)) || now.Sub(h.UpdatedAt) > time.Hour) {
		h.Stale, h.Prices = true, []float64{last}
		return h, true
	}

	// Merge only confirmed 16:00 bars for dates missing from the daily feed.
	// Daily closes win if the final 30-minute bar differs at the closing auction.
	closes := make(map[time.Time]float64)
	for _, b := range bars {
		t := b.Time.In(location)
		if t.Hour() == 16 && t.Minute() == 0 {
			closes[stockDate(t)] = b.Close
		}
	}
	for _, b := range daily {
		closes[stockDate(b.Time.In(location))] = b.Close
	}
	dates := []time.Time{date}
	for d := date.AddDate(0, 0, -1); len(dates) < 6 && !d.Before(date.AddDate(0, 0, -14)); d = d.AddDate(0, 0, -1) {
		if closes[d] > 0 {
			dates = append(dates, d)
		}
	}
	if len(dates) >= 2 {
		h.DayBase = closes[dates[1]]
	}
	// During the next session, a live quote advances the five-session window
	// by one day even when the intraday endpoint is unavailable.
	if h.Basis == "close" && len(dates) >= 5 {
		h.NextWeekBase = closes[dates[4]]
	}
	if len(dates) == 6 {
		h.WeekBase = closes[dates[5]]
		h.Prices = append(h.Prices, h.WeekBase)
	}
	h.Days = min(5, len(dates))
	for i := h.Days - 1; i >= 0; i-- {
		d := dates[i]
		closePrice := closes[d]
		if i == 0 {
			closePrice = last
		}
		var sessionBars []provider.StockBar
		for _, b := range bars {
			if stockDate(b.Time.In(location)).Equal(d) {
				sessionBars = append(sessionBars, b)
			}
		}
		if n := len(sessionBars); n > 0 {
			final := sessionBars[n-1]
			// Do not splice a partial or conflicting series into a daily close.
			if math.Abs(final.Close-closePrice) <= .011 && (closes[d] == 0 || final.Time.In(location).Hour() == 16) {
				for _, b := range sessionBars[:n-1] {
					h.Prices = append(h.Prices, b.Close)
					if i == 0 && final.Time.Sub(b.Time) == time.Hour {
						h.HourBase = b.Close
					}
				}
			}
		}
		h.Prices = append(h.Prices, closePrice)
	}
	return h, true
}
