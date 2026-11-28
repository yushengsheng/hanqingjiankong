package monitor

import (
	"context"
	"marketwatch/internal/model"
	"testing"
	"time"
)

// Additional regressions for mismatches found by the independent stock review.
func TestStockAcceptedTradingStatusesAccumulateHistory(t *testing.T) {
	for _, status := range []string{"TRADING_RESUMED", "SHORT_SALE_RESTRICTED"} {
		t.Run(status, func(t *testing.T) {
			now := time.Now().UTC()
			q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Bid: 724.71, Ask: 724.98, Time: now, TradingStatus: status}
			q.Price = q.Bid + (q.Ask-q.Bid)/2
			feed := &testFeed{quote: q}
			m, db := observationMonitor(t, "alpaca", feed)
			got := m.Observe(context.Background(), now)
			if len(got) != 1 || got[0].Status != "watching" {
				t.Fatalf("accepted stock status blocked: %+v", got)
			}
			stored, err := db.Anchor(context.Background(), q.Market, q.Symbol, q.Feed, now, time.Second)
			if err != nil || stored.Price != q.Price {
				t.Fatalf("history missing: %+v %v", stored, err)
			}
			m.opt.DryRun = true
			m.opt.Rules = []model.Rule{{ID: "resume", Market: "alpaca", Symbol: "QQQ", Window: time.Hour, Direction: "up", Threshold: 5, ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}}
			m.opt.Feeds = map[string]Feed{"alpaca": feed}
			anchor := q
			anchor.Bid, anchor.Ask, anchor.Price = 699.9, 700.1, 700
			anchor.Time = now.Add(-time.Hour)
			if err := db.PutQuotes(context.Background(), []model.Quote{anchor}); err != nil {
				t.Fatal(err)
			}
			result := m.Tick(context.Background(), now)
			if len(result) != 1 || result[0].Status != "observed" || result[0].AnchorPrice != 700 {
				t.Fatalf("valid resumed/restricted stock did not evaluate: %+v", result)
			}
		})
	}
}

func TestStockMidpointUsesProviderFloatFormula(t *testing.T) {
	for _, pair := range [][2]float64{{724.71, 724.98}, {724.22, 725.08}, {337.3, 338.57}} {
		q := model.Quote{Bid: pair[0], Ask: pair[1]}
		q.Price = q.Bid + (q.Ask-q.Bid)/2
		if !validStockMidpoint(q) {
			t.Fatalf("valid provider midpoint rejected: %+v", q)
		}
	}
}
