package provider

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestStockDailyTradingDates(t *testing.T) {
	const data = `{"status":200,"data":[{"t":"2026-12-18","c":677.9,"a":676.3},{"t":"2026-12-17","c":667.39},{"t":"2026-12-04","c":630}]}`
	now := time.Date(2026, 12, 18, 21, 0, 0, 0, time.UTC)
	for symbol, kind := range map[string]string{"QQQ": "e", "AAPL": "s", "BRK.B": "s"} {
		client := &http.Client{Transport: marketTransport(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "stockanalysis.com" || r.URL.Path != "/api/symbol/"+kind+"/"+symbol+"/history" {
				t.Fatal("wrong stock symbol or category")
			}
			return publicResponse(200, data)
		})}
		got, err := StockDaily(t.Context(), client, symbol, now)
		if err != nil || len(got) != 2 || got[0].Close != 667.39 || got[1].Close != 677.90 || got[1].Time.Format("2006-01-02 15:04 MST") != "2026-12-18 00:00 EST" {
			t.Fatal("expected ascending unadjusted trading-day labels")
		}
		got, err = StockDaily(t.Context(), client, symbol, now.Add(-time.Second))
		if err != nil || len(got) != 1 || got[0].Close != 667.39 {
			t.Fatal("accepted today's unfinished daily close")
		}
	}
}

func TestStockIntradayBeijingBars(t *testing.T) {
	const body = `{"rc":0,"data":{"code":"QQQ","market":105,"klines":["2026-12-18 23:00,650,665","2026-12-19 05:00,676,677.90","2026-12-19 05:30,677,700"]}}`
	now := time.Date(2026, 12, 18, 21, 2, 0, 0, time.UTC)
	client := &http.Client{Transport: marketTransport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query()
		if r.URL.Host != "push2his.eastmoney.com" || q.Get("secid") != "105.QQQ" || q.Get("klt") != "30" || q.Get("fqt") != "0" || q.Get("end") != "20261219" {
			t.Fatal("incorrect market, adjustment, or chart period")
		}
		return publicResponse(200, body)
	})}
	got, err := StockIntraday(t.Context(), client, "QQQ", now)
	if err != nil || len(got) != 2 || got[0].Close != 665 || got[1].Close != 677.90 || got[1].Time != now.Add(-2*time.Minute) {
		t.Fatal("expected closed bars across midnight with real timestamps")
	}
}

func TestStockIntradayExactListing(t *testing.T) {
	now := time.Date(2026, 7, 17, 20, 1, 0, 0, time.UTC)
	client := &http.Client{Transport: marketTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "searchapi.eastmoney.com" {
			return publicResponse(200, `{"QuotationCodeTable":{"Data":[{"Code":"OTHER","MktNum":"105","QuoteID":"105.OTHER"},{"Code":"DEMO","MktNum":"106","QuoteID":"106.DEMO"}]}}`)
		}
		if r.URL.Query().Get("secid") != "106.DEMO" {
			t.Fatal("used partial match")
		}
		return publicResponse(200, `{"rc":0,"data":{"code":"DEMO","market":106,"klines":["2026-07-18 04:00,10,11"]}}`)
	})}
	got, err := StockIntraday(t.Context(), client, "DEMO", now)
	if err != nil || len(got) != 1 || got[0].Time != now.Add(-time.Minute) {
		t.Fatal("bad listing or summer session label")
	}
	if _, err = StockIntraday(t.Context(), client, "MISSING", now); !errors.Is(err, ErrNoHistory) {
		t.Fatal("accepted unrelated listing")
	}
}

func TestStockHistoryRejectsInvalidData(t *testing.T) {
	const bar = `{"rc":0,"data":{"code":"QQQ","market":105,"klines":["2026-12-19 05:00,670,677"]}}`
	now := time.Date(2026, 12, 19, 4, 0, 0, 0, time.UTC)
	for _, body := range []string{
		strings.Replace(bar, "QQQ", "OTHER", 1), strings.Replace(bar, "105", "106", 1),
		strings.Replace(bar, "677", "NaN", 1), strings.Replace(bar, "677", "0", 1),
		strings.Replace(bar, "05:00", "05:07", 1),
	} {
		client := &http.Client{Transport: marketTransport(func(*http.Request) (*http.Response, error) { return publicResponse(200, body) })}
		if _, err := StockIntraday(t.Context(), client, "QQQ", now); !errors.Is(err, errResponse) {
			t.Fatal("accepted invalid market data")
		}
	}
	count := 0
	client := &http.Client{Transport: marketTransport(func(*http.Request) (*http.Response, error) { count++; return publicResponse(429, "") })}
	if _, err := StockDaily(t.Context(), client, "../QQQ", now); err == nil || count != 0 {
		t.Fatal("unsafe symbol reached provider")
	}
	if _, err := StockDaily(t.Context(), client, "QQQ", now); err == nil || count != 1 {
		t.Fatal("retried rate limited request")
	}
}
