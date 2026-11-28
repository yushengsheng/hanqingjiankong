package monitor

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"marketwatch/internal/model"
	"marketwatch/internal/provider"
	"testing"
	"time"
)

func checkStockMetadata(t *testing.T, value any, phase string) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["price"] != float64(110) || doc["bid"] != float64(109) || doc["ask"] != float64(111) || doc["phase"] != phase {
		t.Fatalf("missing stock metadata: %s", raw)
	}
}

func TestStockSafetyGatesAndMetadata(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	for _, tc := range []struct {
		name, status, phase, trading string
		err                          error
	}{
		{"closed", "market_closed", "C", "", nil},
		{"halt", "market_halted", "O", "HALT", nil},
		{"closed error", "market_closed", "O", "", provider.ErrMarketClosed},
		{"halt error", "market_halted", "O", "", provider.ErrMarketHalted},
		{"disconnect", "disconnected", "O", "", provider.ErrStreamDisconnected},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Price: 110, Bid: 109, Ask: 111, Phase: tc.phase, TradingStatus: tc.trading, Time: now}
			if tc.name == "disconnect" {
				q.Time = now.Add(-time.Hour)
			}
			f := &testFeed{quote: q, err: tc.err}
			m, db := observationMonitor(t, "alpaca", f)
			m.opt.DryRun = true
			m.opt.Rules = []model.Rule{{ID: "stock", Market: "alpaca", Symbol: "QQQ", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}}
			m.opt.Feeds = map[string]Feed{"alpaca": f}
			a := q
			a.Time = now.Add(-time.Hour)
			a.Bid, a.Ask, a.Price = 99.5, 100.5, 100
			a.Phase, a.TradingStatus = "O", ""
			if err := db.PutQuotes(context.Background(), []model.Quote{a}); err != nil {
				t.Fatal(err)
			}
			obs := m.Observe(context.Background(), now)
			got := m.Tick(context.Background(), now)
			if obs[0].Status != tc.status || got[0].Status != tc.status {
				t.Fatalf("obs=%+v tick=%+v", obs, got)
			}
			// JSON checks avoid counting missing result fields as behavioral RED.
			checkStockMetadata(t, obs[0], tc.phase)
			checkStockMetadata(t, got[0], tc.phase)
			_, err := db.Anchor(context.Background(), q.Market, q.Symbol, q.Feed, now, time.Second)
			if !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("unavailable current quote stored")
			}
			stats, err := db.Stats(context.Background())
			if err != nil || stats["events"] != 0 || f.anchorCalls != 0 {
				t.Fatalf("unsafe evaluation %v %v", stats, err)
			}
		})
	}
}
