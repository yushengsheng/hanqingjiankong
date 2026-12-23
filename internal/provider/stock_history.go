package provider

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// StockBar is display-only. Intraday Time is the bar end; a daily Time is
// the New York trading date at midnight, not the time of a trade.
type StockBar struct {
	Time  time.Time
	Close float64
}

var (
	newYorkMu sync.Mutex
	newYork   *time.Location
)

// NewYorkLocation shares US market calendar rules across chart requests.
// Retry a missing zone file on the next request, without using a fixed offset.
func NewYorkLocation() (*time.Location, error) {
	newYorkMu.Lock()
	defer newYorkMu.Unlock()
	if newYork != nil {
		return newYork, nil
	}
	loc, err := time.LoadLocation("America/New_York")
	if err == nil {
		newYork = loc
	}
	return loc, err
}

func stockHistoryStart(symbol string, now time.Time) (time.Time, error) {
	if !validSymbol(symbol) || strings.ToUpper(symbol) != symbol || !validTime(now) {
		return time.Time{}, errResponse
	}
	ny, err := NewYorkLocation()
	if err != nil {
		return time.Time{}, err
	}
	year, month, day := now.In(ny).Date()
	return time.Date(year, month, day-13, 0, 0, 0, 0, ny), nil
}

// Avoid a second request for common listings. Resolve other tickers by
// exact US quote ID, never the first partial search match.
func stockMarketID(ctx context.Context, client *http.Client, symbol string) (string, error) {
	switch symbol {
	case "QQQ", "AAPL", "NVDA", "TSLA", "MSFT", "GOOG", "GOOGL", "AMZN", "META", "AMD", "AVGO", "INTC", "NFLX":
		return "105", nil
	case "JPM", "BAC", "KO", "DIS", "V", "MA", "XOM", "ORCL":
		return "106", nil
	case "SPY", "IVV", "VOO", "DIA":
		return "107", nil
	}
	var result struct {
		QuotationCodeTable struct {
			Data []struct{ Code, MktNum, QuoteID string }
		}
	}
	query := url.Values{"input": {symbol}, "type": {"14"}, "count": {"10"}}
	if err := getJSON(ctx, client, "https://searchapi.eastmoney.com", "/api/suggest/get", query, &result); err != nil {
		return "", err
	}
	for _, row := range result.QuotationCodeTable.Data {
		switch row.MktNum {
		case "105", "106", "107":
			if row.Code == symbol && row.QuoteID == row.MktNum+"."+symbol {
				return row.MktNum, nil
			}
		}
	}
	return "", ErrNoHistory
}

// StockIntraday reads unadjusted Eastmoney 30-minute bars. Unlike daily
// dates, this feed labels a US session in Beijing time, across midnight.
func StockIntraday(ctx context.Context, client *http.Client, symbol string, now time.Time) ([]StockBar, error) {
	start, err := stockHistoryStart(symbol, now)
	if err != nil {
		return nil, err
	}
	client = noRedirectClient(client)
	market, err := stockMarketID(ctx, client, symbol)
	if err != nil {
		return nil, err
	}
	beijing := time.FixedZone("CST", 8*60*60)
	query := url.Values{
		"secid": {market + "." + symbol}, "klt": {"30"}, "fqt": {"0"},
		"beg": {start.In(beijing).Format("20060102")}, "end": {now.In(beijing).Format("20060102")},
		"fields1": {"f1,f2,f3,f4,f5,f6"}, "fields2": {"f51,f52,f53,f54,f55,f56"},
	}
	var result struct {
		RC   int
		Data *struct {
			Code   string
			Market int
			Klines []string
		}
	}
	if err := getJSON(ctx, client, "https://push2his.eastmoney.com", "/api/qt/stock/kline/get", query, &result); err != nil {
		return nil, err
	}
	if result.RC != 0 || result.Data == nil || result.Data.Code != symbol || strconv.Itoa(result.Data.Market) != market {
		return nil, errResponse
	}
	var out []StockBar
	for _, row := range result.Data.Klines {
		fields := strings.SplitN(row, ",", 4)
		if len(fields) < 3 {
			return nil, errResponse
		}
		at, err := time.ParseInLocation("2006-01-02 15:04", fields[0], beijing)
		if err != nil || at.Minute()%30 != 0 {
			return nil, errResponse
		}
		if at.Before(start) || at.After(now) {
			continue
		}
		price, err := strconv.ParseFloat(fields[2], 64)
		if err != nil || !validPrice(price) || len(out) > 0 && !at.After(out[len(out)-1].Time) {
			return nil, errResponse
		}
		out = append(out, StockBar{Time: at.UTC(), Close: price})
	}
	if len(out) == 0 {
		return nil, ErrNoHistory
	}
	return out, nil
}

// StockDaily reads unadjusted closes (c, not adjusted a) from StockAnalysis.
// A current-day row may update throughout the session; wait until 16:00 ET
// even on shortened trading days.
func StockDaily(ctx context.Context, client *http.Client, symbol string, now time.Time) ([]StockBar, error) {
	start, err := stockHistoryStart(symbol, now)
	if err != nil {
		return nil, err
	}
	kind := "s"
	switch symbol {
	case "QQQ", "SPY", "IVV", "VOO", "DIA", "IWM", "VTI", "TQQQ", "SQQQ", "SOXL", "SOXS", "GLD", "SLV", "TLT":
		kind = "e"
	}
	var result struct {
		Status int
		Data   []struct {
			Date  string  `json:"t"`
			Close float64 `json:"c"`
		}
	}
	path := "/api/symbol/" + kind + "/" + symbol + "/history"
	if err := getJSON(ctx, noRedirectClient(client), "https://stockanalysis.com", path, url.Values{"range": {"1M"}}, &result); err != nil {
		return nil, err
	}
	if result.Status != http.StatusOK {
		return nil, errResponse
	}
	var out []StockBar
	for _, row := range result.Data {
		day, err := time.ParseInLocation(time.DateOnly, row.Date, start.Location())
		if err != nil {
			return nil, errResponse
		}
		if day.Before(start) || now.Before(day.Add(16*time.Hour)) || day.Weekday() == time.Saturday || day.Weekday() == time.Sunday {
			continue
		}
		if !validPrice(row.Close) || len(out) > 0 && !day.Before(out[len(out)-1].Time) {
			return nil, errResponse
		}
		out = append(out, StockBar{Time: day, Close: row.Close})
	}
	if len(out) == 0 {
		return nil, ErrNoHistory
	}
	slices.Reverse(out)
	return out, nil
}
