package webpanel

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/provider"
)

func TestStockMarketFridayClose(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	friday := time.Date(2026, 12, 18, 0, 0, 0, 0, ny)
	saturday := friday.Add(32 * time.Hour)
	session := model.StockSession{Close: 677.80, PreviousClose: 667.39, Phase: "C", ReceivedAt: saturday.UTC()}
	daily := []provider.StockBar{
		{Time: friday.AddDate(0, 0, -7), Close: 640},
		{Time: friday.AddDate(0, 0, -4), Close: 635},
		{Time: friday.AddDate(0, 0, -3), Close: 643},
		{Time: friday.AddDate(0, 0, -2), Close: 650},
		{Time: friday.AddDate(0, 0, -1), Close: 667.39},
		{Time: friday, Close: 677.90},
	}
	bars := []provider.StockBar{
		{Time: friday.Add(15 * time.Hour).UTC(), Close: 674},
		{Time: friday.Add(15*time.Hour + 30*time.Minute).UTC(), Close: 676},
		{Time: friday.Add(16 * time.Hour).UTC(), Close: 677.90},
	}
	for _, tc := range []struct {
		name, venue string
		daily, bars []provider.StockBar
		hour        float64
	}{
		{"dated close beats snapshot", "StockAnalysis", daily, bars, 674},
		{"daily chart without intraday data", "StockAnalysis", daily, nil, 0},
		{"closing auction differs from bar", "StockAnalysis", daily, append(slices.Clone(bars[:2]), provider.StockBar{Time: bars[2].Time, Close: 677.80}), 0},
		{"missing Friday daily close", "东方财富", daily[:5], bars, 674},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ok := stockMarketHistory("QQQ", saturday, tc.daily, tc.bars, session)
			if !ok || h.Basis != "close" || h.Stale || h.Venue != tc.venue || h.TradeDate != "2026-12-18" {
				t.Fatalf("wrong close source or trading date: %+v", h)
			}
			if h.Days != 5 || h.WeekBase != 640 || h.NextWeekBase != 635 || h.DayBase != 667.39 || h.HourBase != tc.hour {
				t.Fatalf("wrong change baselines: %+v", h)
			}
			want := []float64{640, 635, 643, 650, 667.39}
			if tc.hour != 0 {
				want = append(want, 674, 676)
			}
			if !slices.Equal(h.Prices, append(want, 677.90)) {
				t.Fatalf("incorrect chart or mixed close sources: %v", h.Prices)
			}
		})
	}

	t.Run("undated reference stays undated", func(t *testing.T) {
		h, ok := stockMarketHistory("QQQ", saturday, daily[:5], nil, session)
		if !ok || h.Basis != "indicative" || h.Venue != "Binance" || h.TradeDate != "" ||
			!slices.Equal(h.Prices, []float64{677.80}) || h.HourBase != 0 || h.DayBase != 0 || h.WeekBase != 0 {
			t.Fatalf("undated snapshot promoted to a dated close: %+v", h)
		}
	})
	t.Run("regular end without any daily feed", func(t *testing.T) {
		h, ok := stockMarketHistory("QQQ", saturday, nil, bars, session)
		if !ok || h.Basis != "close" || h.Venue != "东方财富" || h.TradeDate != "2026-12-18" ||
			!h.UpdatedAt.Equal(bars[2].Time) || h.HourBase != 674 || h.DayBase != 0 || h.WeekBase != 0 ||
			!slices.Equal(h.Prices, []float64{674, 676, 677.90}) {
			t.Fatalf("missing daily feed lost the regular-session close: %+v", h)
		}
	})
}

func TestStockMarketPendingClose(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	// During daylight saving time 15:30 New York is already the next day in Beijing.
	end := time.Date(2026, 7, 10, 19, 30, 0, 0, time.UTC)
	day := []provider.StockBar{{Time: time.Date(2026, 7, 9, 0, 0, 0, 0, ny), Close: 105}}
	bars := []provider.StockBar{{Time: end.Add(-time.Hour), Close: 104}, {Time: end, Close: 107}}
	for _, delay := range []time.Duration{10 * time.Minute, 35 * time.Minute, 61 * time.Minute} {
		now := end.Add(delay).In(ny)
		h, ok := stockMarketHistory("QQQ", now, day, bars, model.StockSession{})
		if !ok || h.Basis != "delayed" || h.TradeDate != "2026-07-10" || !h.UpdatedAt.Equal(end) {
			t.Fatalf("intraday bar mislabeled at %v: %+v", delay, h)
		}
		if delay > time.Hour {
			if !h.Stale || !slices.Equal(h.Prices, []float64{107}) || h.HourBase != 0 || h.DayBase != 0 {
				t.Fatalf("old delayed bar retained changes: %+v", h)
			}
		} else if h.Stale || h.HourBase != 104 || h.DayBase != 105 || h.WeekBase != 0 || !slices.Equal(h.Prices, []float64{105, 104, 107}) {
			t.Fatalf("partial chart gained unsupported changes: %+v", h)
		}
	}
	h, ok := stockMarketHistory("QQQ", end.In(ny), day, nil, model.StockSession{})
	if !ok || h.TradeDate != "2026-07-09" || !slices.Equal(h.Prices, []float64{105}) {
		t.Fatal("prior close labeled as today's during trading")
	}
	if _, ok := stockMarketHistory("QQQ", end.Add(time.Hour).In(ny), day, nil, model.StockSession{}); ok {
		t.Fatal("prior close remained current after the next regular session ended")
	}
}

func TestStockMarketEndpointFallback(t *testing.T) {
	for _, available := range []bool{true, false} {
		p := setupSymbolPanel(t)
		p.cfg.EquitySource = "binance_stocks"
		p.cfg.Markets.Alpaca.Symbols = []string{"QQQ"}
		p.opt.StockMarket = func(_ context.Context, symbol string, now time.Time) ([]provider.StockBar, []provider.StockBar, model.StockSession) {
			if symbol != "QQQ" {
				t.Fatal("wrong saved symbol")
			}
			if !available {
				return nil, nil, model.StockSession{}
			}
			ny, err := time.LoadLocation("America/New_York")
			if err != nil {
				t.Fatal(err)
			}
			date := lastRegularDate(now.In(ny))
			return []provider.StockBar{{Time: date, Close: 677.90}}, nil, model.StockSession{Close: 677.80, ReceivedAt: now, Phase: "C"}
		}
		p.opt.StockChart = func(_ context.Context, _ config.Config, _ string, now time.Time) ([]model.Quote, error) {
			if available {
				t.Fatal("local midpoint consulted despite a confirmed close")
			}
			old := now.AddDate(0, 0, -7)
			return []model.Quote{{Time: old.Add(-time.Hour), Price: 633}, {Time: old, Price: 635.95}}, nil
		}
		cookie, _ := login(t, p)
		w := request(p, "GET", "/api/equity-history?symbol=QQQ", "", cookie, "")
		var h marketHistory
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &h) != nil || h.Symbol != "QQQ" || h.Source != "binance_stocks" {
			t.Fatal("invalid stock chart response")
		}
		if available {
			if h.Basis != "close" || h.Stale || h.TradeDate == "" || !slices.Equal(h.Prices, []float64{677.90}) {
				t.Fatalf("confirmed close displaced by a reference: %+v", h)
			}
		} else if !h.Stale || h.Basis != "midpoint" || !slices.Equal(h.Prices, []float64{635.95}) ||
			h.HourBase != 0 || h.DayBase != 0 || h.WeekBase != 0 || h.Days != 0 || h.TradeDate != "" {
			t.Fatalf("old local midpoint treated as current: %+v", h)
		}
	}
}

func TestStockCloseTTLOverDSTWeekend(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	for _, day := range []time.Time{
		time.Date(2026, 3, 8, 12, 0, 0, 0, ny),
		time.Date(2026, 11, 1, 12, 0, 0, 0, ny),
	} {
		open := day.Add(stockCloseTTL(day.UTC(), time.Minute))
		if open.Weekday() != time.Monday || open.Hour() != 9 || open.Minute() != 30 {
			t.Errorf("cached past the next opening or refreshed early: %v", open)
		}
	}
}
