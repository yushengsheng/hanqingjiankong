package runtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"marketwatch/internal/config"
	"marketwatch/internal/extreme"
	"marketwatch/internal/monitor"
	"marketwatch/internal/stockradar"
)

// Only synthetic private caches and loopback endpoints are used. The ordinary
// observation feed is cold: it has never received a source-timed BBO.
func watchDisplayController(t *testing.T) (*Controller, config.Config, string) {
	t.Helper()
	now := time.Now().Truncate(time.Millisecond)
	historyTime := now.Add(-48 * time.Hour).UTC().Format(time.RFC3339Nano)
	cfg := testConfig(t)
	cfg.EquitySource = "binance_stocks"
	cfg.Markets = &config.MarketsConfig{Alpaca: config.MarketGroup{Symbols: []string{"AAPL", "NVDA", "MISSING"}}}
	c := newController(t, cfg, nil)
	path := filepath.Join(t.TempDir(), "stocks.json")
	cache := fmt.Sprintf(`{"version":1,"catalog_at":%d,"rows":[{"listing":{"symbol":"AA"}},{"listing":{"symbol":"AAPL"}},{"listing":{"symbol":"NVDA"},"quote":{"t":%d,"p":149.8,"mp":"C"}}]}`, now.UnixMilli(), now.Add(-48*time.Hour).UnixMilli())
	if err := os.WriteFile(path, []byte(cache), 0600); err != nil {
		t.Fatal(err)
	}
	display := fmt.Sprintf(`[{"symbol":"AA","listed":0,"after":0,"snapshot":{"t":%d,"p":99}},{"symbol":"AAPL","listed":0,"after":0,"snapshot":{"t":%d,"p":358.2}}]`, now.UnixMilli(), now.UnixMilli())
	if err := os.WriteFile(path+".display", []byte(display), 0600); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableStockRadar(path, func() (string, string, error) { return strings.Repeat("b", 64), "synthetic", nil }); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/directory" {
			fmt.Fprint(w, `{"symbols":[{"symbol":"AA"},{"symbol":"AAPL"},{"symbol":"NVDA"}]}`)
			return
		}
		peer, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer peer.Close()
		_, _, _ = peer.ReadMessage()
	}))
	t.Cleanup(server.Close)
	c.stockRadar.SetURLs(server.URL+"/directory", "ws"+strings.TrimPrefix(server.URL, "http")+"/price")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.stockRadar.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	waitFor(t, func() bool {
		return c.stockRadar.Status().CatalogCount == 3 && len(c.StockSymbols("AAPL", 0, 1).Items) == 1
	})
	return c, cfg, historyTime
}

func stockWatchRows(t *testing.T, status map[string]any) []any {
	t.Helper()
	rows, ok := status["stock_watch_display"].([]any)
	if !ok {
		t.Fatalf("cold watchlist has no display-only reference prices: %v", status["stock_watch_display"])
	}
	return rows
}

func TestStockWatchDisplayColdStartSnapshotKeepsObservationAndStoreUntouched(t *testing.T) {
	c, _, historyTime := watchDisplayController(t)
	c.watchQuotes = []monitor.Observation{{Market: "alpaca", Symbol: "AAPL", Status: "market_closed"}}
	c.results = []monitor.Result{{Market: "alpaca", Symbol: "AAPL", Status: "market_closed"}}
	observationJSON, _ := json.Marshal(c.watchQuotes)
	resultJSON, _ := json.Marshal(c.results)
	var observations, results any
	if err := json.Unmarshal(observationJSON, &observations); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(resultJSON, &results); err != nil {
		t.Fatal(err)
	}
	before, err := c.active.db.Stats(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for range 3 {
		status := statusMap(t, c)
		rows := stockWatchRows(t, status)
		if len(rows) != 3 {
			t.Fatalf("display must be bounded by exact watchlist, got %v", rows)
		}
		aapl, nvda, missing := rows[0].(map[string]any), rows[1].(map[string]any), rows[2].(map[string]any)
		if aapl["symbol"] != "AAPL" || aapl["price"] != 358.2 || aapl["state"] != "snapshot" || aapl["price_kind"] != "bid" || aapl["quote_time"] != nil || aapl["queried_at"] == nil || aapl["display_only"] != true {
			t.Fatalf("snapshot lost provenance or matched AA: %v", aapl)
		}
		if nvda["price"] != 149.8 || nvda["quote_time"] != historyTime || nvda["queried_at"] != nil || nvda["state"] != "historical" || nvda["phase"] != "C" || nvda["display_only"] != true {
			t.Fatalf("history source time/phase changed: %v", nvda)
		}
		if missing["state"] != "unavailable" || missing["price"] != nil || missing["quote_time"] != nil || missing["queried_at"] != nil || missing["display_only"] != true {
			t.Fatalf("nonmember acquired a price: %v", missing)
		}
		if !reflect.DeepEqual(status["watch_quotes"], observations) || !reflect.DeepEqual(status["last_results"], results) {
			t.Fatalf("display mutated alert/observation inputs: %v %v", status["watch_quotes"], status["last_results"])
		}
		stocks := status["stock_extreme_status"].(map[string]any)
		for _, board := range []map[string]any{stocks["gainers"].(map[string]any), stocks["losers"].(map[string]any), stocks["bid_rank"].(map[string]any)["gainers"].(map[string]any), stocks["bid_rank"].(map[string]any)["losers"].(map[string]any)} {
			for window, values := range board {
				if len(values.([]any)) != 0 {
					t.Fatalf("display entered %s ranking: %v", window, values)
				}
			}
		}
	}
	after, err := c.active.db.Stats(context.Background())
	if err != nil || !reflect.DeepEqual(before, after) || after["quotes"] != 0 || after["events"] != 0 || after["outbox"] != 0 {
		t.Fatalf("display wrote store/history/notifications: %v -> %v (%v)", before, after, err)
	}
}

func TestStockWatchDisplayTracksAppliedWatchlistAndSourceWithoutStaleRows(t *testing.T) {
	c, cfg, _ := watchDisplayController(t)
	assertSymbols := func(want ...string) {
		t.Helper()
		status := statusMap(t, c)
		var got []string
		if rows, ok := status["stock_watch_display"].([]any); ok {
			for _, row := range rows {
				got = append(got, row.(map[string]any)["symbol"].(string))
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("stale or wrong-source watch display: got %v want %v", got, want)
		}
	}
	assertSymbols("AAPL", "NVDA", "MISSING")
	next := cfg
	next.Markets = &config.MarketsConfig{Alpaca: config.MarketGroup{Symbols: []string{"NVDA"}}, Binance: config.MarketGroup{Symbols: []string{"BTCUSDT"}}}
	if err := c.Apply(next, nil, func() error { assertSymbols("AAPL", "NVDA", "MISSING"); return nil }); err != nil {
		t.Fatal(err)
	}
	assertSymbols("NVDA")
	for _, source := range []string{"alpaca", "binance_futures"} {
		next.EquitySource = source
		if err := c.Apply(next, nil, nil); err != nil {
			t.Fatal(err)
		}
		assertSymbols()
	}
	next.EquitySource = "binance_stocks"
	next.Markets = &config.MarketsConfig{}
	if err := c.Apply(next, nil, nil); err != nil {
		t.Fatal(err)
	}
	assertSymbols()
	next.Markets = &config.MarketsConfig{Alpaca: config.MarketGroup{Symbols: []string{"AAPL"}}}
	if err := c.Apply(next, nil, nil); err != nil {
		t.Fatal(err)
	}
	assertSymbols("AAPL")
}

func TestStockWatchDisplayLeavesFreshMidpointAndHaltedObservationUnchanged(t *testing.T) {
	c, _, _ := watchDisplayController(t)
	for _, state := range []string{"observed", "halted", "stale"} {
		t.Run(state, func(t *testing.T) {
			quoteTime := time.Now().UTC().Truncate(time.Millisecond)
			observation := monitor.Observation{Market: "alpaca", Symbol: "AAPL", Status: state, Feed: "binance-stock-midpoint", Price: 360, Bid: 359, Ask: 361, QuoteTime: quoteTime}
			c.mu.Lock()
			c.watchQuotes = []monitor.Observation{observation}
			c.mu.Unlock()
			status := statusMap(t, c)
			row := stockWatchRows(t, status)[0].(map[string]any)
			if row["price"] != 358.2 || row["display_only"] != true {
				t.Fatalf("reference fallback missing: %v", row)
			}
			got := status["watch_quotes"].([]any)[0].(map[string]any)
			if got["price"] != float64(360) || got["bid"] != float64(359) || got["ask"] != float64(361) || got["status"] != state || got["quote_time"] != quoteTime.Format(time.RFC3339Nano) || got["feed"] != observation.Feed {
				t.Fatalf("reference overwrote observation contract: %v", got)
			}
		})
	}
}

func TestStockWatchDisplayColdProviderWithClosedOrHaltedStateHasNoAlertPrice(t *testing.T) {
	for _, state := range []string{"market_closed", "market_halted"} {
		t.Run(state, func(t *testing.T) {
			c, cfg, _ := watchDisplayController(t)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				peer, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer peer.Close()
				stamp := time.Now().UnixMilli()
				frame := fmt.Sprintf(`{"stream":"price","data":{"e":"price","rates":[{"s":"AAPL","mp":"C","t":%d}]}}`, stamp)
				if state == "market_halted" {
					frame = fmt.Sprintf(`{"stream":"AAPL@tradingStatus","data":{"e":"tradingStatus","symbol":"AAPL","status":"HALTED","time":%d}}`, stamp)
				}
				if err := peer.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
					return
				}
				_, _, _ = peer.ReadMessage()
			}))
			t.Cleanup(server.Close)
			cfg.Binance.StocksWSURL = "ws" + strings.TrimPrefix(server.URL, "http")
			cfg.Markets = &config.MarketsConfig{Alpaca: config.MarketGroup{Symbols: []string{"AAPL"}, Strategies: []config.Strategy{{ID: "stock", Window: time.Minute, Threshold: 5, Direction: "both", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: 2 * time.Minute, MaxPriceAge: time.Minute}}}}
			if err := c.Apply(cfg, nil, nil); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			var workers sync.WaitGroup
			for _, runner := range c.active.runners {
				workers.Go(func() { _ = runner.Run(ctx) })
			}
			t.Cleanup(func() { cancel(); workers.Wait() })
			observations := c.active.monitor.Observe(ctx, time.Now())
			results := c.active.monitor.Tick(ctx, time.Now())
			if len(observations) != 1 || observations[0].Status != state || observations[0].Price != 0 || !observations[0].QuoteTime.IsZero() {
				t.Fatalf("cold provider fixture did not reproduce zero-price %s: %+v", state, observations)
			}
			// Preserve the existing cold-closed rule contract: without a BBO
			// its result is unavailable, while Observe says market_closed.
			wantRuleStatus := state
			if state == "market_closed" {
				wantRuleStatus = "unavailable"
			}
			if len(results) != 1 || results[0].Status != wantRuleStatus || results[0].Price != 0 || !results[0].QuoteTime.IsZero() {
				t.Fatalf("closed/halted rule acquired an alert price: %+v", results)
			}
			c.mu.Lock()
			c.watchQuotes, c.results = observations, results
			c.mu.Unlock()
			status := statusMap(t, c)
			row := stockWatchRows(t, status)[0].(map[string]any)
			if row["price"] != 358.2 || row["quote_time"] != nil || row["queried_at"] == nil || row["display_only"] != true {
				t.Fatalf("cold provider did not receive isolated snapshot display: %v", row)
			}
			stats, err := c.active.db.Stats(ctx)
			if err != nil || stats["quotes"] != 0 || stats["events"] != 0 || stats["outbox"] != 0 {
				t.Fatalf("closed/halted display changed alert storage: %v (%v)", stats, err)
			}
		})
	}
}

func TestStockWatchDisplayStatusRetriesGenerationChangedDuringPolicyRead(t *testing.T) {
	cfg := testConfig(t)
	cfg.EquitySource = "binance_stocks"
	cfg.Markets = &config.MarketsConfig{Alpaca: config.MarketGroup{Symbols: []string{"AAPL"}}}
	c := newController(t, cfg, nil)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	c.stockRadar = stockradar.New("", nil, func() extreme.Config {
		policy := c.stockPolicy()
		once.Do(func() { close(entered); <-release })
		return policy
	}, nil, nil)
	done := make(chan any, 1)
	go func() { done <- c.Status() }()
	<-entered
	next := cfg
	next.Markets = &config.MarketsConfig{Alpaca: config.MarketGroup{Symbols: []string{"NVDA"}}}
	policy := config.StockExtremeConfig(cfg)
	policy.Threshold5m++
	next.StockExtreme = &policy
	if err := c.Apply(next, nil, func() error { return nil }); err != nil {
		close(release)
		t.Fatal(err)
	}
	close(release)
	select {
	case value := <-done:
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var status map[string]any
		if err := json.Unmarshal(data, &status); err != nil {
			t.Fatal(err)
		}
		rows := stockWatchRows(t, status)
		stockConfig := status["stock_extreme_status"].(map[string]any)["config"].(map[string]any)
		if stockConfig["threshold_5m"] != policy.Threshold5m {
			t.Fatalf("status retained prior-generation stock policy: %s", data)
		}
		if status["config_revision"] != float64(2) || len(rows) != 1 || rows[0].(map[string]any)["symbol"] != "NVDA" {
			t.Fatalf("status mixed old watchlist and new generation: %s", data)
		}
	case <-time.After(time.Second):
		t.Fatal("status deadlocked with policy callback or Apply")
	}
}

func TestStockWatchDisplayAbsentWithoutRadar(t *testing.T) {
	cfg := testConfig(t)
	cfg.EquitySource = "binance_stocks"
	cfg.Markets = &config.MarketsConfig{Alpaca: config.MarketGroup{Symbols: []string{"AAPL"}}}
	c := newController(t, cfg, nil)
	if got := statusMap(t, c)["stock_watch_display"]; got != nil {
		t.Fatalf("display exists without a scanner: %v", got)
	}
}
