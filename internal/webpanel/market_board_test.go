package webpanel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const boardURL = "/api/markets?market=binance"
const chartURL = "/api/market-history?symbol=BTCUSDT"
const boardFixture = `[{"symbol":"BTCUSDT","lastPrice":"10","priceChangePercent":"-1.5","highPrice":"12","lowPrice":"8","volume":"3","quoteVolume":"31.5"}]`

func TestMarketBoardAuthSnapshotAndHistory(t *testing.T) {
	var listCalls, chartCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/ticker/24hr":
			listCalls.Add(1)
			fmt.Fprint(w, boardFixture)
		case "/api/v3/klines":
			chartCalls.Add(1)
			end, _ := strconv.ParseInt(r.URL.Query().Get("endTime"), 10, 64)
			fmt.Fprintf(w, `[[%d,0,0,0,"10",0,%d]]`, end-time.Hour.Milliseconds()+1, end)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	p, _ := setupPanel(t)
	p.cfg.Binance.BaseURL = srv.URL
	for _, url := range []string{boardURL, chartURL} {
		if w := request(p, "GET", url, "", nil, ""); w.Code != http.StatusUnauthorized {
			t.Fatal("board or history exposed without login")
		}
	}
	session, _ := login(t, p)
	get := func(path string) *httptest.ResponseRecorder { return request(p, "GET", path, "", session, "") }
	var doc Settings
	if w := get("/api/settings"); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &doc) != nil || doc.Markets == nil {
		t.Fatal("missing market watchlist")
	}
	if get("/api/markets?market=other").Code != 400 || get(chartURL).Code != 503 || listCalls.Load() != 0 || chartCalls.Load() != 0 {
		t.Fatal("unsolicited provider fetch")
	}
	w := transportRequest(p, "GET", boardURL, "", session, "", http.Header{"Accept-Encoding": {"gzip"}})
	var got marketSnapshot
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" || json.Unmarshal(transportBody(t, w), &got) != nil || got.Stale || len(got.Items) != 1 || got.UpdatedAt.IsZero() {
		t.Fatal("board response invalid")
	}
	if get("/api/market-history?symbol=UNKNOWNUSDT").Code != 400 || chartCalls.Load() != 0 {
		t.Fatal("non-listed symbol reached provider")
	}
	var hours marketHistory
	if w := get(chartURL); w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &hours) != nil || hours.Symbol != "BTCUSDT" || len(hours.Prices) != 1 || hours.Prices[0] != 10 || hours.UpdatedAt.IsZero() {
		t.Fatal("chart response invalid")
	}
	if get(chartURL).Code != 200 || get(boardURL).Code != 200 || listCalls.Load() != 1 || chartCalls.Load() != 1 {
		t.Fatal("market caches failed")
	}
}

func TestMarketBoardFailureAndStaleExpiry(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if calls.Add(1) == 2 {
			fmt.Fprint(w, boardFixture)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	p, _ := setupPanel(t)
	p.cfg.Binance.BaseURL = srv.URL
	session, _ := login(t, p)
	get := func() *httptest.ResponseRecorder { return request(p, "GET", boardURL, "", session, "") }
	if get().Code != 503 || get().Code != 503 || calls.Load() != 1 {
		t.Fatal("cold failure was not suppressed")
	}
	p.board.retryAt = time.Time{}
	if get().Code != 200 {
		t.Fatal("board recovery failed")
	}
	first := p.board.current()
	checkMarketSnapshot(t, first.reply, first)
	p.board.retryAt = time.Time{}
	if get().Code != 200 || get().Code != 200 || calls.Load() != 3 {
		t.Fatal("stale fallback failed")
	}
	old := *p.board.current()
	checkMarketSnapshot(t, old.reply, old)
	checkMarketSnapshot(t, first.reply, first)
	if first.Stale || !old.Stale || old.UpdatedAt != first.UpdatedAt {
		t.Fatal("stale cache mutated or re-dated previous snapshot")
	}
	old.UpdatedAt = time.Now().Add(-6 * time.Minute)
	p.board.snapshot.Store(&old)
	if get().Code != 503 || request(p, "GET", chartURL, "", session, "").Code != 503 {
		t.Fatal("expired snapshot was reused")
	}
}

func TestMarketRequestsCoalesceIndependently(t *testing.T) {
	var lists, charts atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/klines" {
			if charts.Add(1) == 1 {
				close(started)
			}
			<-release
			w.WriteHeader(503)
			return
		}
		lists.Add(1)
		fmt.Fprint(w, boardFixture)
	}))
	defer srv.Close()
	p, _ := setupPanel(t)
	p.cfg.Binance.BaseURL = srv.URL
	session, _ := login(t, p)
	batch := func(url string, code int) {
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				if request(p, "GET", url, "", session, "").Code != code {
					t.Error("unexpected concurrent response")
				}
			})
		}
		wg.Wait()
	}
	batch(boardURL, 200)
	done := make(chan struct{})
	go func() { defer close(done); batch(chartURL, 503) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		close(release)
		t.Fatal("missing chart request")
	}
	ready := make(chan struct{})
	go func() { defer close(ready); batch(boardURL, 200); batch("/api/settings", 200) }()
	select {
	case <-ready:
	case <-time.After(3 * time.Second):
		t.Error("history blocked other routes")
	}
	close(release)
	<-done
	if lists.Load() != 1 || charts.Load() != 1 {
		t.Fatal("requests were not coalesced")
	}
}

func TestMarketHistoryLimits(t *testing.T) {
	for _, active := range []int{0, 3} {
		cache := historyCache{active: active, window: time.Now()}
		if active == 0 {
			cache.requests = 90
		}
		if _, code := cache.get(context.Background(), "BTCUSDT", time.Minute, nil); code != 429 {
			t.Fatal("history limit missing")
		}
	}
}

func TestMarketBoardFirstAlertFromEmptySettings(t *testing.T) {
	fixture := setupSymbolPanel(t)
	opt := fixture.opt
	opt.Config = fixture.cfg
	opt.Config.DryRun = true
	opt.Config.EquitySource = "binance_stocks"
	opt.Config.Markets.Binance.Symbols = []string{}
	opt.Config.Markets.Alpaca.Symbols = []string{}
	p, err := New(opt)
	if err != nil {
		t.Fatal("could not initialize empty simulation")
	}
	session, csrf := login(t, p)
	call := func(method, path, body string) Settings {
		t.Helper()
		w := request(p, method, path, body, session, csrf)
		var doc Settings
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &doc) != nil || doc.Revision == "" {
			t.Fatalf("%s %s: unexpected response (status %d)", method, path, w.Code)
		}
		return doc
	}
	start := call("GET", "/api/settings", "")
	if !start.DryRun || start.EquitySource != "binance_stocks" || start.Markets == nil ||
		len(start.Markets.Binance.Symbols)+len(start.Markets.Alpaca.Symbols)+len(start.Alerts)+len(start.Webhooks) != 0 {
		t.Fatal("expected an empty simulated portfolio")
	}
	hooks := call("POST", "/api/webhooks", fmt.Sprintf(`{"revision":%q,"webhooks":[{"id":"desk","name":"Desk","url":"https://receiver.invalid/market"}]}`, start.Revision))
	if hooks.Revision == start.Revision || hooks.Revision != p.revision {
		t.Fatal("webhook did not publish its new revision")
	}
	saved := call("POST", "/api/symbol-alerts", watchAlertBody(p, "binance", "BTCUSDT"))
	got := call("GET", "/api/settings", "")
	if !got.DryRun || got.EquitySource != start.EquitySource || got.Revision != saved.Revision || got.Revision == hooks.Revision {
		t.Fatal("mode, source or revision changed unexpectedly")
	}
	if got.Markets == nil || len(got.Markets.Alpaca.Symbols) != 0 ||
		len(got.Markets.Binance.Symbols) != 1 || got.Markets.Binance.Symbols[0] != "BTCUSDT" {
		t.Fatal("first alert did not add its symbol to the correct market")
	}
	if len(got.Webhooks) != 1 || !got.Webhooks[0].Configured || got.Webhooks[0].ID != "desk" || got.Webhooks[0].URL != "" {
		t.Fatal("webhook was not retained privately")
	}
	if len(got.Alerts) != 1 || got.Alerts[0].Market != "binance" || got.Alerts[0].Symbol != "BTCUSDT" ||
		len(got.Alerts[0].Strategies) != 1 || got.Alerts[0].Strategies[0].WebhookID != got.Webhooks[0].ID {
		t.Fatal("saved alert did not retain its destination")
	}
}
