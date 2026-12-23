package runtime

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"marketwatch/internal/config"
	"marketwatch/internal/monitor"
)

func TestWatchStatusPreservesStockMidpointAndTradingState(t *testing.T) {
	cfg := testConfig(t)
	cfg.EquitySource = "binance_stocks"
	c := newController(t, cfg, nil)
	for _, state := range []string{"observed", "halted", "stale"} {
		t.Run(state, func(t *testing.T) {
			quoteTime := time.Now().UTC().Truncate(time.Millisecond)
			observation := monitor.Observation{Market: "alpaca", Symbol: "AAPL", Status: state, Feed: "binance-stock-midpoint", Price: 360, Bid: 359, Ask: 361, QuoteTime: quoteTime}
			c.mu.Lock()
			c.watchQuotes = []monitor.Observation{observation}
			c.mu.Unlock()
			status := statusMap(t, c)
			got := status["watch_quotes"].([]any)[0].(map[string]any)
			if got["price"] != float64(360) || got["bid"] != float64(359) || got["ask"] != float64(361) || got["status"] != state || got["quote_time"] != quoteTime.Format(time.RFC3339Nano) || got["feed"] != observation.Feed {
				t.Fatalf("status overwrote observation contract: %v", got)
			}
		})
	}
}

func TestClosedOrHaltedStocksHaveNoAlertPrice(t *testing.T) {
	for _, state := range []string{"market_closed", "market_halted"} {
		t.Run(state, func(t *testing.T) {
			cfg := testConfig(t)
			cfg.EquitySource = "binance_stocks"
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
			cfg.Markets = &config.MarketsConfig{Alpaca: config.MarketGroup{Symbols: []string{"AAPL"}}}
			cfg.Alerts[0].Market = "alpaca"
			cfg.Alerts[0].Symbol = "AAPL"
			c := newController(t, cfg, nil)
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
			stats, err := c.active.db.Stats(ctx)
			if err != nil || stats["quotes"] != 0 || stats["events"] != 0 || stats["outbox"] != 0 {
				t.Fatalf("closed/halted quote changed alert storage: %v (%v)", stats, err)
			}
		})
	}
}
