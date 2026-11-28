package monitor

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"testing"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/provider"
)

func TestStockSpreadRejectsWideQuoteBeforeHistoryOrEvent(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Second)
	quote := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Bid: 693, Ask: 761.15, Time: now}
	quote.Price = quote.Bid + (quote.Ask-quote.Bid)/2
	feed := &testFeed{quote: quote}
	m, db := observationMonitor(t, quote.Market, feed)
	m.opt.DryRun = false // If wrongly triggered, an outbox row is created too.
	m.opt.Feeds = map[string]Feed{quote.Market: feed}
	m.opt.Rules = []model.Rule{{ID: "wide-spread", Market: quote.Market, Symbol: quote.Symbol, Window: time.Hour, Direction: "both", Threshold: 4, ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}}
	anchor := quote
	anchor.Bid, anchor.Ask, anchor.Price, anchor.Time = 689.9, 690.1, 690, now.Add(-time.Hour)
	if err := db.PutQuotes(ctx, []model.Quote{anchor}); err != nil {
		t.Fatal(err)
	}
	result := m.Tick(ctx, now)[0]
	observation := m.Observe(ctx, now)[0]
	if result.Status != "wide_spread" || observation.Status != "wide_spread" || result.Price != quote.Price || observation.Bid != quote.Bid || observation.Ask != quote.Ask || result.EventID != "" || result.AnchorPrice != 0 {
		t.Fatalf("wide quote must be display-only: status=%s observation=%s result=%+v", result.Status, observation.Status, result)
	}
	if _, err := db.Anchor(ctx, quote.Market, quote.Symbol, quote.Feed, now, 0); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("wide quote available as an anchor: %v", err)
	}
	stats, err := db.Stats(ctx)
	if err != nil || stats["quotes"] != 1 || stats["events"] != 0 || stats["outbox"] != 0 {
		t.Fatalf("wide quote polluted database: %v %v", stats, err)
	}

	feed.quote = model.Quote{Market: quote.Market, Symbol: quote.Symbol, Feed: quote.Feed, Bid: 724.9, Ask: 725.1, Price: 725, Time: now.Add(time.Millisecond)}

	result = m.Tick(ctx, now)[0]
	if result.Status != "triggered" || result.AnchorPrice != 690 {
		t.Fatalf("narrow quote did not resume evaluation: %+v", result)
	}
}

func TestStockSpreadCannotUseUnqualifiedAnchors(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Bid: 109.9, Ask: 110.1, Price: 110, Time: now}
	f := &testFeed{quote: q}
	m, db := observationMonitor(t, q.Market, f)
	m.opt.DryRun = true
	m.opt.Feeds = map[string]Feed{q.Market: f}
	m.opt.Rules = []model.Rule{{ID: "qualified-only", Market: q.Market, Symbol: q.Symbol, Window: time.Hour, Direction: "both", Threshold: 5, ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}}
	a := q
	a.Bid, a.Ask, a.Price, a.Time = 0, 0, 100, now.Add(-time.Hour)
	wide := a
	wide.Bid, wide.Ask, wide.Time = 90, 110, a.Time.Add(-time.Second)
	for _, invalid := range []model.Quote{a, wide} {
		if err := db.PutQuotes(ctx, []model.Quote{invalid}); err == nil {
			t.Fatalf("unqualified quote was stored: %+v", invalid)
		}
	}
	if got := m.Tick(ctx, now)[0]; got.Status != "warming_up" || got.AnchorPrice != 0 || got.EventID != "" {
		t.Fatalf("used unverifiable history as an alert anchor: %+v", got)
	}
	qualified := a
	qualified.Bid, qualified.Ask, qualified.Time = 99.5, 100.5, a.Time.Add(-2*time.Second)
	if err := db.PutQuotes(ctx, []model.Quote{qualified}); err != nil {
		t.Fatal(err)
	}
	if got := m.Tick(ctx, now)[0]; got.Status != "triggered" || !got.AnchorTime.Equal(qualified.Time) || got.AnchorPrice != 100 {
		t.Fatalf("next valid anchor was not selected: %+v", got)
	}
}

func TestStockSpreadDoesNotHideMarketClosure(t *testing.T) {
	now := time.Now().UTC()
	q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Bid: 693, Ask: 761.15, Phase: "C", Time: now.Add(-time.Hour)}
	q.Price = q.Bid + (q.Ask-q.Bid)/2
	f := &testFeed{quote: q, err: provider.ErrMarketClosed}
	m, _ := observationMonitor(t, q.Market, f)
	got := m.Observe(context.Background(), now)[0]
	if got.Status != "market_closed" || got.Price != q.Price || math.Abs(9.37-(got.Ask-got.Bid)/got.Price*100) > .01 {
		t.Fatalf("lost closed session or last bid/ask: %+v", got)
	}
}

func TestStockSpreadDecimalBoundary(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	for _, tc := range []struct {
		bid, ask float64
		status   string
	}{{19.9, 20.1, "watching"}, {41.79, 42.21, "watching"}, {99.499, 100.501, "wide_spread"}} {
		q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Bid: tc.bid, Ask: tc.ask, Time: now}
		q.Price = q.Bid + (q.Ask-q.Bid)/2
		m, db := observationMonitor(t, q.Market, &testFeed{quote: q})
		got := m.Observe(ctx, now)[0]
		_, err := db.Anchor(ctx, q.Market, q.Symbol, q.Feed, now, 0)
		if got.Status != tc.status || (err == nil) != (tc.status == "watching") {
			t.Errorf("bid/ask %v/%v: got %s, anchor err %v, wanted %s", tc.bid, tc.ask, got.Status, err, tc.status)
		}
	}
}
