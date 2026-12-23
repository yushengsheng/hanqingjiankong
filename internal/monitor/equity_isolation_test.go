package monitor

import (
	"context"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
	"path/filepath"
	"testing"
	"time"
)

// Existing storage semantics must segregate both anchors and cooldown/rearm
// state by actual feed, despite the shared market key.
func TestEquitySourceDoesNotReuseOtherFeedHistoryOrState(t *testing.T) {
	ctx := context.Background()
	db, err := store.Open(filepath.Join(t.TempDir(), "feeds.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	rule := model.Rule{ID: "same", Market: "alpaca", Symbol: "QQQ", Window: time.Hour, Threshold: 5, Direction: "up", Cooldown: 24 * time.Hour, ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	for _, name := range []string{"binance-stock-midpoint", "spot"} {
		q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: name, Price: 110, Time: now}
		q.Bid, q.Ask = 109.99, 110.01
		a := q
		a.Price, a.Bid, a.Ask = 100, 99.99, 100.01
		a.Time = now.Add(-time.Hour)
		if err := db.PutQuotes(ctx, []model.Quote{a}); err != nil {
			t.Fatal(err)
		}
		if e, err := db.Evaluate(ctx, rule, q, a, now, time.Minute, true); err != nil || e == nil {
			t.Fatalf("seed %s: %v", name, err)
		}
	}
	q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-equity-perp-last", Price: 110, Time: now}
	a := q
	a.Price = 100
	a.Time = now.Add(-time.Hour)
	feed := &testFeed{quote: q, anchor: a}
	m, err := New(Options{Store: db, Rules: []model.Rule{rule}, Feeds: map[string]Feed{"alpaca": feed}, DryRun: true, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	got := m.Tick(ctx, now)
	if len(got) != 1 || got[0].Status != "triggered" || feed.anchorCalls != 1 || got[0].Feed != q.Feed {
		t.Fatalf("foreign source state/history reused: %+v anchor=%d", got, feed.anchorCalls)
	}
}
