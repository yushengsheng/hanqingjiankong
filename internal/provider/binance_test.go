package provider

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestBinanceLatestUsesActualTradeTime(t *testing.T) {
	tradeTime := time.Date(2026, 10, 16, 14, 0, 2, 123000000, time.UTC)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v3/aggTrades" || r.URL.Query().Get("symbol") != "BTCUSDT" || r.URL.Query().Get("limit") != "1" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"p":"64321.5","T":1792159202123}]`))
	}))
	defer server.Close()
	q, err := NewBinance(server.URL, server.Client()).Latest(context.Background(), "BTCUSDT")
	if err != nil {
		t.Fatal(err)
	}
	if q.Market != "binance" || q.Symbol != "BTCUSDT" || q.Feed != "spot" || q.Price != 64321.5 || !q.Time.Equal(tradeTime) {
		t.Fatalf("unexpected quote: %+v", q)
	}
}

func TestBinanceAnchorClosedBoundary(t *testing.T) {
	end := time.Date(2026, 10, 16, 14, 1, 0, 0, time.UTC).Add(-time.Millisecond)
	for _, tc := range []struct {
		name      string
		target    time.Time
		tolerance time.Duration
		wantTime  time.Time
		wantPrice float64
		missing   bool
	}{
		{"exact close", end, 0, end, 100, false},
		{"before close", end.Add(-time.Millisecond), time.Minute, end.Add(-time.Minute), 90, false},
		{"outside tolerance", end.Add(-time.Millisecond), time.Second, time.Time{}, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				if r.URL.Path != "/api/v3/klines" || q.Get("symbol") != "BTCUSDT" || q.Get("interval") != "1m" || q.Get("limit") != "2" || q.Get("endTime") != fmt.Sprint(tc.target.UnixMilli()) {
					t.Errorf("unexpected anchor request: %s", r.URL)
				}
				_, _ = fmt.Fprintf(w, `[[%d,"0","0","0","90","1",%d],[%d,"0","0","0","100","1",%d]]`, end.Add(-2*time.Minute+time.Millisecond).UnixMilli(), end.Add(-time.Minute).UnixMilli(), end.Add(-time.Minute+time.Millisecond).UnixMilli(), end.UnixMilli())
			}))
			defer server.Close()
			q, err := NewBinance(server.URL, server.Client()).Anchor(context.Background(), "BTCUSDT", tc.target, tc.tolerance)
			if tc.missing {
				if !errors.Is(err, ErrNoHistory) {
					t.Fatalf("want no history, got %v", err)
				}
				return
			}
			if err != nil || !q.Time.Equal(tc.wantTime) || q.Price != tc.wantPrice || q.Market != "binance" || q.Symbol != "BTCUSDT" || q.Feed != "spot" {
				t.Fatalf("quote=%+v error=%v", q, err)
			}
		})
	}
}

func TestBinanceAnchorRejectsMalformedBar(t *testing.T) {
	for _, body := range []string{
		`[[1792159200000,"0","0","0","100","1",1792159259999],[1792159200000,"0","0","0","100","1",1792159259999],[1792159200000,"0","0","0","100","1",1792159259999]]`,
		`[[null,"0","0","0","100","1",1792159259999]]`,
		`[[1792159200000,"0","0","0","100","1",1792159260000]]`,
		`[[1792159200001,"0","0","0","100","1",1792159260000]]`,
		`[[1792159260000,"0","0","0","100","1",1792159259999]]`,
		`[[1792159200000,"0","0","0","0","1",1792159259999]]`,
		`[[1792159200000,"0","0","0","NaN","1",1792159259999]]`,
		`[[1792159200000,"0","0","0",100,"1",1792159259999]]`,
		`[[1792159200000,"0","0","0","100"]]`,
		`[[1792159200000,"0","0","0","100","1",1792159259999],null]`,
		`[[1792159200000,"0","0","0","100","1",1792159259999],[1792159200000,"0","0","0","100"]]`,
	} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer server.Close()
			q, err := NewBinance(server.URL, server.Client()).Anchor(context.Background(), "BTCUSDT", time.Date(2026, 10, 16, 14, 2, 0, 0, time.UTC), time.Minute)
			if err == nil || errors.Is(err, ErrNoHistory) {
				t.Fatalf("accepted/misclassified malformed bar: %+v %v", q, err)
			}
		})
	}
}

func TestBinanceLatestRejectsMalformedTrade(t *testing.T) {
	for _, body := range []string{
		`[]`, `{}`, `[{"p":"1"}]`, `[{"T":1792159202123}]`,
		`[{"p":"0","T":1792159202123}]`, `[{"p":"-1","T":1792159202123}]`,
		`[{"p":"NaN","T":1792159202123}]`, `[{"p":"+Inf","T":1792159202123}]`,
		`[{"p":"1","T":0}]`, `[{"p":"1","T":-1}]`,
		`[{"p":"1","T":999999999999999999}]`,
		`[{"p":"1","T":1792159202123}] trailing`,
	} {
		t.Run(body, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
			defer server.Close()
			q, err := NewBinance(server.URL, server.Client()).Latest(context.Background(), "BTCUSDT")
			if err == nil {
				t.Fatalf("accepted malformed trade: %+v (finite=%v)", q, !math.IsNaN(q.Price) && !math.IsInf(q.Price, 0))
			}
			if strings.Contains(err.Error(), body) {
				t.Fatal("raw response leaked")
			}
		})
	}
}

func TestPriceWireFormats(t *testing.T) {
	for _, tc := range []struct {
		raw            string
		quoted, number float64
	}{
		{`"10.25"`, 10.25, 10.25}, {`10.25`, 0, 10.25},
		{`"1.25e2"`, 125, 125}, {`"1\u002e5"`, 1.5, 1.5},
		{`"+3"`, 3, 0}, {`"012"`, 12, 0}, {`"\u002b3"`, 3, 0},
		{`null`, 0, 0}, {`"null"`, 0, 0}, {`""`, 0, 0}, {`" 12 "`, 0, 0},
		{`"NaN"`, 0, 0}, {`"Inf"`, 0, 0}, {`"1e999"`, 0, 0},
		{`-1`, 0, 0}, {`"0"`, 0, 0}, {`[2]`, 0, 0}, {`{}`, 0, 0},
	} {
		raw := []byte(tc.raw)
		if got := decimalPrice(priceText(raw)); got != tc.quoted {
			t.Errorf("quoted price %s: got %v, want %v", tc.raw, got, tc.quoted)
		}
		if got := numberPrice(raw); got != tc.number {
			t.Errorf("number price %s: got %v, want %v", tc.raw, got, tc.number)
		}
	}
}
