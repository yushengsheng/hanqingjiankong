package runtime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/monitor"
	"marketwatch/internal/provider"
	"marketwatch/internal/store"
)

type fixtureOnlyTransport struct {
	host string
	base http.RoundTripper
}

func (f fixtureOnlyTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host != f.host {
		return nil, errors.New("non-fixture request blocked")
	}
	return f.base.RoundTrip(r)
}

func TestBuildFeedsBinanceEquityWithoutCredentialLookup(t *testing.T) {
	cfg, err := config.Parse([]byte("equity_source: binance_futures\nmarkets:\n  alpaca:\n    symbols: [QQQ]\n    strategies: []\nalerts: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	calls := 0
	alerts, observations := BuildFeeds(cfg, &http.Client{Timeout: time.Second}, func(string) string { calls++; return "" })
	if calls != 0 {
		t.Fatalf("Binance equity consulted Alpaca credentials %d times", calls)
	}
	if _, ok := alerts["alpaca"].(*provider.BinanceEquity); !ok {
		t.Fatalf("wrong alert source %T", alerts["alpaca"])
	}
	if alerts["alpaca"] != observations["alpaca"] {
		t.Fatal("observation and alert sources differ")
	}
}

func TestBinanceEquityNoKeysObservationAndHourTick(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/fapi/v1/exchangeInfo":
			fmt.Fprint(w, `{"symbols":[{"symbol":"QQQUSDT","pair":"QQQUSDT","baseAsset":"QQQ","quoteAsset":"USDT","marginAsset":"USDT","status":"TRADING","contractType":"TRADIFI_PERPETUAL","underlyingType":"EQUITY","underlyingSubType":["TradFi"]}]}`)
		case "/fapi/v1/aggTrades":
			if r.URL.Query().Get("symbol") != "QQQUSDT" || r.URL.Query().Get("limit") != "1" {
				t.Errorf("wrong actual-trade request: %s", r.URL.RawQuery)
			}
			fmt.Fprintf(w, `[{"p":"101","T":%d}]`, now.UnixMilli())
		case "/fapi/v1/klines":
			closeAt := now.Add(-time.Hour).Truncate(time.Minute).Add(-time.Millisecond)
			fmt.Fprintf(w, `[[%d,"100","102","99","100","1",%d]]`, closeAt.Add(-59999*time.Millisecond).UnixMilli(), closeAt.UnixMilli())
		default:
			t.Errorf("non-futures request: %s", r.URL.Path)
			http.Error(w, "unexpected", 500)
		}
	}))
	defer srv.Close()
	cfg, err := config.Parse([]byte("equity_source: binance_futures\nmarkets:\n  alpaca:\n    symbols: [QQQ]\n    strategies: []\nendpoints: [{id: desk, name: Desk, url_env: DESK_URL, headers_env: DESK_HEADERS}]\nalerts:\n  - market: alpaca\n    symbol: QQQ\n    strategies: [{id: hour, window: 1h, threshold_percent: 50, direction: both, webhook_id: desk}]\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Binance.FuturesURL = srv.URL
	fixtureURL, _ := url.Parse(srv.URL)
	client := srv.Client()
	client.Transport = fixtureOnlyTransport{host: fixtureURL.Host, base: client.Transport}
	alerts, observations := BuildFeeds(cfg, client, func(string) string { t.Error("unexpected credentials lookup"); return "" })
	db, err := store.Open(filepath.Join(t.TempDir(), "fixture.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := monitor.New(monitor.Options{Store: db, Rules: cfg.Rules, Watchlist: ConfigWatchlist(cfg), Feeds: alerts, ObservationFeeds: observations, DryRun: true, TTL: time.Minute, HistoryRetention: cfg.HistoryRetention, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	observed := m.Observe(context.Background(), now)
	if len(observed) != 1 || observed[0].Status != "watching" || observed[0].Feed != "binance-equity-perp-last" {
		t.Fatalf("observation: %+v", observed)
	}
	tick := m.Tick(context.Background(), now)
	if len(tick) != 1 || tick[0].Status != "observed" || tick[0].AnchorPrice != 100 || tick[0].Feed != "binance-equity-perp-last" {
		t.Fatalf("hour Tick: %+v", tick)
	}
	stats, err := db.Stats(context.Background())
	if err != nil || stats["events"] != 0 {
		t.Fatalf("unexpected alerts: %v %v", stats, err)
	}
	if _, err := observations["alpaca"].Latest(context.Background(), "NOTLISTED"); err == nil {
		t.Fatal("unknown equity observation reported success")
	}
}
