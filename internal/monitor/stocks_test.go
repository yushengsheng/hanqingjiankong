package monitor

import (
	"context"
	"database/sql"
	"errors"
	"marketwatch/internal/model"
	"testing"
	"time"
)

func TestStockObserveWithoutAlertsPersistsHistory(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Millisecond)
	q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Price: 100, Bid: 99.5, Ask: 100.5, Time: now}
	f := &testFeed{quote: q}
	m, db := observationMonitor(t, "alpaca", f)
	got := m.Observe(context.Background(), now)
	if len(got) != 1 || got[0].Status != "watching" {
		t.Fatalf("%+v", got)
	}
	a, err := db.Anchor(context.Background(), q.Market, q.Symbol, q.Feed, now, time.Second)
	if err != nil || a.Price != 100 {
		t.Fatalf("observation did not build stock history: %+v %v", a, err)
	}
	stats, err := db.Stats(context.Background())
	if err != nil || stats["events"] != 0 || stats["pending"] != 0 {
		t.Fatalf("%v %v", stats, err)
	}
	f.quote.Time = now.Add(-3 * time.Minute)
	m.Observe(context.Background(), now)
	_, err = db.Anchor(context.Background(), q.Market, q.Symbol, q.Feed, f.quote.Time, time.Second)
	if !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("stale quote stored: %v", err)
	}
}

func TestStockTickNoHistoryNeverFallsBackToProviderAnchor(t *testing.T) {
	now := time.Now().UTC()
	q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Price: 110, Bid: 109.5, Ask: 110.5, Time: now}
	a := q
	a.Bid, a.Ask, a.Price = 99.5, 100.5, 100
	a.Time = now.Add(-time.Hour)
	f := &testFeed{quote: q, anchor: a}
	m, db := observationMonitor(t, "alpaca", f)
	m.opt.DryRun = true
	m.opt.Rules = []model.Rule{{ID: "stock", Market: "alpaca", Symbol: "QQQ", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}}
	m.opt.Feeds = map[string]Feed{"alpaca": f}
	// Wrong-feed history must not warm the new midpoint series.
	wrong := a
	wrong.Feed = "binance-equity-perp-last"
	if err := db.PutQuotes(context.Background(), []model.Quote{wrong}); err != nil {
		t.Fatal(err)
	}
	got := m.Tick(context.Background(), now)
	if len(got) != 1 || got[0].Status != "warming_up" || got[0].AnchorPrice != 0 || f.anchorCalls != 0 {
		t.Fatalf("stock synthesized history: %+v calls=%d", got, f.anchorCalls)
	}
	if err := db.PutQuotes(context.Background(), []model.Quote{a}); err != nil {
		t.Fatal(err)
	}
	got = m.Tick(context.Background(), now)
	if got[0].Status != "triggered" || got[0].AnchorPrice != 100 {
		t.Fatalf("persisted same-feed history unused: %+v", got)
	}
}
