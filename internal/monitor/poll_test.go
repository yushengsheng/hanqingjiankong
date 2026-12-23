package monitor

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/provider"
)

// Different prices expose a second read, even if both replies are fresh.
type changingFeed struct {
	first, second model.Quote
	err           error
	calls         int
}

func (f *changingFeed) Latest(context.Context, string) (model.Quote, error) {
	f.calls++
	if f.calls == 1 {
		return f.first, f.err
	}
	return f.second, nil
}
func (*changingFeed) Anchor(context.Context, string, time.Time, time.Duration) (model.Quote, error) {
	return model.Quote{}, provider.ErrNoHistory
}

func TestPollDisplayReusesOnlyFreshValidatedRESTTrades(t *testing.T) {
	for _, tc := range []struct {
		name, market, feed string
		age                time.Duration
		invalid, failed    bool
		wantReads          int
	}{
		{"spot", "binance", "spot", 0, false, false, 1},
		{"perpetual", "alpaca", "binance-equity-perp-last", 0, false, false, 1},
		{"stream", "alpaca", model.BinanceStockMidpointFeed, 0, false, false, 2},
		{"strict second rule", "binance", "spot", 45 * time.Second, false, false, 2},
		{"stale for display", "binance", "spot", 3 * time.Minute, false, false, 2},
		{"wrong symbol", "binance", "spot", 0, true, false, 2},
		{"failed fetch", "binance", "spot", 0, false, true, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			q := model.Quote{Market: tc.market, Symbol: "QQQ", Feed: tc.feed, Price: 100, Time: now}
			if tc.feed == model.BinanceStockMidpointFeed {
				q.Bid, q.Ask = 100, 100
			}
			f := &changingFeed{first: q, second: q}
			f.first.Time = now.Add(-tc.age)
			if tc.invalid {
				f.first.Symbol = "OTHER"
			}
			if tc.failed {
				f.err = errors.New("synthetic failure")
			}
			f.second.Price = 110
			if tc.feed == model.BinanceStockMidpointFeed {
				f.second.Bid, f.second.Ask = 110, 110
			}
			m, db := observationMonitor(t, tc.market, f)
			r := model.Rule{Market: tc.market, Symbol: "QQQ", Window: time.Hour, MaxPriceAge: 5 * time.Minute, ID: "one"}
			m.opt.DryRun = true
			m.opt.Rules = []model.Rule{r}
			if tc.name == "strict second rule" {
				r.ID = "two"
				r.MaxPriceAge = 30 * time.Second
				m.opt.Rules = append(m.opt.Rules, r)
			}
			results, watches := m.Poll(t.Context(), now)
			if len(results) != len(m.opt.Rules) || len(watches) != 1 || watches[0].Status != "watching" || f.calls != tc.wantReads {
				t.Fatalf("unexpected poll counts: %d rules, %d observations, %d reads", len(results), len(watches), f.calls)
			}
			want := 100.0
			if tc.wantReads == 2 {
				want = 110
			}
			if watches[0].Price != want {
				t.Fatalf("display price %.1f, want %.1f", watches[0].Price, want)
			}
			if q.Feed == model.BinanceStockMidpointFeed {
				saved, err := db.Anchor(t.Context(), q.Market, q.Symbol, q.Feed, now, 0)
				if err != nil || saved.Price != want {
					t.Fatal("a changed second stream sample must replace the first price")
				}
			}
			if tc.name == "strict second rule" && (results[1].Status != "stale" || results[1].Price != 100) {
				t.Fatal("a display-only refresh changed the alert snapshot")
			}
			if tc.invalid || tc.failed {
				if stats, err := db.Stats(t.Context()); err != nil || stats["quotes"] != 0 || stats["events"] != 0 {
					t.Fatal("display refreshed alert history")
				}
			}
		})
	}
}

// Both APIs expose the quote as flat JSON fields. Adding an observation field
// should not require a duplicate mapping for rule status.
func TestResultIncludesObservationFields(t *testing.T) {
	now := time.Now().UTC()
	o := Observation{Market: "alpaca", Symbol: "QQQ", Status: "watching"}
	o.setQuote(model.Quote{Price: 100, Bid: 99, Ask: 101, Time: now, Feed: model.BinanceStockMidpointFeed, Phase: "T", TradingStatus: "TRADING_RESUMED"})
	data, err := json.Marshal(Result{Observation: o, RuleID: "sample", Window: "1h", AnchorPrice: 90})
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Observation
		RuleID string  `json:"rule_id"`
		Anchor float64 `json:"anchor_price"`
	}
	if err = json.Unmarshal(data, &doc); err != nil || doc.Observation != o || doc.RuleID != "sample" || doc.Anchor != 90 {
		t.Fatal("rule status no longer exposes flat observation and alert fields")
	}
}
