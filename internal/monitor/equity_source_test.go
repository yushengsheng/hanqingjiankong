package monitor

import (
	"context"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
	"path/filepath"
	"testing"
	"time"
)

func TestEquityAnchorCacheUsesActualFeedNotLegacyMarket(t *testing.T) {
	for _, feed := range []string{"binance-equity-perp-last", "iex", "sip"} {
		t.Run(feed, func(t *testing.T) {
			db, err := store.Open(filepath.Join(t.TempDir(), "cache.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			now := time.Now().UTC()
			rule := model.Rule{ID: "hour", Market: "alpaca", Symbol: "QQQ", Window: time.Hour, Threshold: 50, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
			q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: feed, Price: 101, Time: now}
			cached := q
			cached.Time = now.Add(-time.Hour)
			cached.Price = 100
			remote := cached
			remote.Price = 90
			f := &testFeed{quote: q, anchor: remote}
			if err := db.PutQuotes(context.Background(), []model.Quote{cached}); err != nil {
				t.Fatal(err)
			}
			m, err := New(Options{Store: db, Rules: []model.Rule{rule}, Feeds: map[string]Feed{"alpaca": f}, DryRun: true, TTL: time.Minute, HistoryRetention: 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
			if err != nil {
				t.Fatal(err)
			}
			got := m.Tick(context.Background(), now)
			expected, calls := 90.0, 1
			if feed == "binance-equity-perp-last" {
				expected, calls = 100, 0
			}
			if len(got) != 1 || got[0].AnchorPrice != expected || f.anchorCalls != calls {
				t.Fatalf("feed=%s results=%+v anchor calls=%d", feed, got, f.anchorCalls)
			}
		})
	}
}
