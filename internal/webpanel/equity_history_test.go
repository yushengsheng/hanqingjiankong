package webpanel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
)

func TestEquityHistorySavedSymbolsAndSimulation(t *testing.T) {
	p := setupSymbolPanel(t)
	p.cfg.EquitySource = "binance_stocks"
	const chart = "/api/equity-history?symbol=AAPL"
	reads := 0
	p.opt.StockChart = func(ctx context.Context, cfg config.Config, symbol string, now time.Time) ([]model.Quote, error) {
		reads++
		if symbol != "AAPL" || cfg.EquitySource != "binance_stocks" || now.IsZero() {
			t.Fatal("incorrect history request")
		}
		if cfg.DryRun {
			return nil, nil
		}
		return []model.Quote{{Time: now.Add(-time.Hour), Price: 100}, {Time: now, Price: 101}}, nil
	}
	if request(p, "GET", chart, "", nil, "").Code != http.StatusUnauthorized {
		t.Fatal("stock history available without a session")
	}
	session, _ := login(t, p)
	get := func(path string) *httptest.ResponseRecorder { return request(p, "GET", path, "", session, "") }
	if get("/api/equity-history?symbol=MSFT").Code != http.StatusBadRequest || reads != 0 {
		t.Fatal("unlisted symbol reached stock history")
	}
	for _, dry := range []bool{true, false, true, false} {
		p.cfg.DryRun = dry
		w := get(chart)
		var h marketHistory
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &h) != nil || h.Source != "binance_stocks" || h.Symbol != "AAPL" {
			t.Fatal("bad stock history response")
		}
		if dry {
			if h.Prices == nil || len(h.Prices) != 0 || !h.UpdatedAt.IsZero() || h.HourBase != 0 || h.DayBase != 0 || h.WeekBase != 0 {
				t.Fatal("missing simulation data must stay empty")
			}
		} else if !slices.Equal(h.Prices, []float64{100, 101}) || h.HourBase != 100 {
			t.Fatal("live and simulation caches mixed")
		}
	}
	p.cfg.Markets.Alpaca.Symbols = nil
	if get(chart).Code != http.StatusBadRequest || reads != 2 {
		t.Fatal("read through a removed symbol or failed to reuse per-mode cache")
	}
}

func TestEquityHistorySeparatesPerpetualStockAndSpot(t *testing.T) {
	var metadata, bars atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/ticker/24hr":
			fmt.Fprint(w, strings.ReplaceAll(boardFixture, "BTCUSDT", "QQQUSDT"))
		case "/fapi/v1/exchangeInfo":
			metadata.Add(1)
			fmt.Fprint(w, `{"symbols":[{"symbol":"QQQUSDT","pair":"QQQUSDT","baseAsset":"QQQ","quoteAsset":"USDT","marginAsset":"USDT",
				"status":"TRADING","contractType":"TRADIFI_PERPETUAL","underlyingType":"EQUITY","underlyingSubType":["TradFi"]}]}`)
		case "/api/v3/klines", "/fapi/v1/klines":
			q := r.URL.Query()
			end, err := strconv.ParseInt(q.Get("endTime"), 10, 64)
			if err != nil || q.Get("symbol") != "QQQUSDT" || q.Get("interval") != "1h" || q.Get("limit") != "169" {
				t.Error("incorrect hourly request")
			}
			price := 10
			if r.URL.Path == "/fapi/v1/klines" {
				bars.Add(1)
				price = 20
			}
			fmt.Fprintf(w, `[[%d,"10","25","5","%d","1",%d]]`, end-time.Hour.Milliseconds()+1, price, end)
		default:
			t.Error("unexpected data source")
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, _ := setupPanel(t)
	p.cfg.Binance.BaseURL, p.cfg.Binance.FuturesURL = srv.URL, srv.URL
	p.cfg.Markets.Alpaca.Symbols = []string{"QQQUSDT"}
	p.opt.StockChart = func(_ context.Context, _ config.Config, _ string, now time.Time) ([]model.Quote, error) {
		return []model.Quote{{Time: now, Price: 30}}, nil
	}
	session, _ := login(t, p)
	get := func(path string) *httptest.ResponseRecorder { return request(p, "GET", path, "", session, "") }
	check := func(path, source string, want float64) {
		t.Helper()
		w := get(path + "?symbol=QQQUSDT")
		var h marketHistory
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &h) != nil || h.Symbol != "QQQUSDT" || h.Source != source || !slices.Equal(h.Prices, []float64{want}) || h.UpdatedAt.IsZero() {
			t.Fatalf("incorrect chart for %q", source)
		}
	}
	if get(boardURL).Code != 200 {
		t.Fatal("missing spot board")
	}
	check("/api/market-history", "", 10)
	p.cfg.EquitySource = "binance_stocks"
	check("/api/equity-history", "binance_stocks", 30)
	p.cfg.EquitySource = "binance_futures"
	if get("/api/equity-history?symbol=QQQ").Code != 400 || metadata.Load() != 0 {
		t.Fatal("unsaved alias reached the exchange")
	}
	check("/api/equity-history", "binance_futures", 20)
	check("/api/equity-history", "binance_futures", 20)
	check("/api/market-history", "", 10)
	if metadata.Load() != 1 || bars.Load() != 1 {
		t.Fatal("expected a single validated perpetual history request")
	}
}

func TestStockHistoryNewYorkSessionBoundaries(t *testing.T) {
	// Monday 20:00 in New York falls at 01:00 UTC Tuesday in winter and 00:00 in summer.
	for _, start := range []time.Time{
		time.Date(2026, 1, 13, 1, 0, 0, 0, time.UTC),
		time.Date(2026, 7, 14, 0, 0, 0, 0, time.UTC),
	} {
		samples := []model.Quote{
			{Time: start.Add(-time.Second), Price: 90},
			{Time: start, Price: 100},
			{Time: start.Add(15 * time.Hour), Price: 110},
		}
		h, err := stockHistory("AAPL", samples)
		if err != nil || h.Days != 2 || h.DayBase != 100 || h.HourBase != 0 || h.WeekBase != 0 {
			t.Errorf("wrong session at %s", start)
		}
	}
}

func TestStockHistoryFiveObservedSessionsAndHourlyReference(t *testing.T) {
	// Monday to Friday followed by Sunday at 20:00 after the spring time change.
	at := func(day, hour, minute int) time.Time {
		return time.Date(2026, 3, day, hour, minute, 0, 0, time.UTC)
	}
	samples := []model.Quote{
		{Time: at(2, 15, 0), Price: 80},
		{Time: at(3, 15, 0), Price: 81},
		{Time: at(4, 15, 0), Price: 82},
		{Time: at(5, 15, 0), Price: 83},
		{Time: at(6, 15, 0), Price: 84},
		{Time: at(9, 0, 0), Price: 85},
		{Time: at(9, 0, 12), Price: 86},
		{Time: at(9, 0, 28), Price: 87},
		{Time: at(9, 1, 12), Price: 88},
	}
	h, err := stockHistory("AAPL", samples)
	if err != nil || h.Days != 5 || h.HourBase != 86 || h.DayBase != 85 || h.WeekBase != 81 || !h.UpdatedAt.Equal(at(9, 1, 12)) {
		t.Fatal("missing exact hourly reference or wrong five-session range")
	}
	if !slices.Equal(h.Prices, []float64{81, 82, 83, 84, 87, 88}) {
		t.Fatal("chart should skip the weekend and retain each half-hour's last sample")
	}
	for minute, want := range map[int]float64{6: 0, 7: 86, 13: 0} {
		samples[6].Time = at(9, 0, minute)
		h, err := stockHistory("AAPL", samples)
		if err != nil || h.HourBase != want {
			t.Errorf("incorrect one-hour tolerance for minute %d", minute)
		}
	}
}
