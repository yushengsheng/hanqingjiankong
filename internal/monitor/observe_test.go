package monitor

import (
	"context"
	"errors"
	"marketwatch/internal/model"
	"marketwatch/internal/provider"
	"marketwatch/internal/store"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func observationMonitor(t *testing.T, market string, f Feed) (*Monitor, *store.Store) {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "observe.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	m, err := New(Options{Store: db, Watchlist: []WatchSymbol{{market, "QQQ"}, {market, "QQQ"}}, ObservationFeeds: map[string]Feed{market: f}, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	return m, db
}
func TestObserveLatestOnlyWithoutStrategies(t *testing.T) {
	now := time.Now().UTC()
	f := &testFeed{quote: model.Quote{Market: "binance", Symbol: "QQQ", Feed: "spot", Price: 100, Time: now}}
	m, db := observationMonitor(t, "binance", f)
	got := m.Observe(context.Background(), now)
	if len(got) != 1 || got[0].Status != "watching" || got[0].Price != 100 {
		t.Fatalf("observation-only latest missing: %+v", got)
	}
	if f.latestCalls != 1 || f.anchorCalls != 0 {
		t.Fatalf("observation fetched history or duplicates: %+v", f)
	}
	if len(m.Tick(context.Background(), now)) != 0 {
		t.Fatal("observation generated rule result")
	}
	if err := m.Deliver(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	stats, err := db.Stats(context.Background())
	if err != nil || stats["events"] != 0 || stats["pending"] != 0 {
		t.Fatalf("observation produced event: %v %v", stats, err)
	}
}
func TestPublicReferenceNeverEvaluatesAlerts(t *testing.T) {
	now := time.Now().UTC()
	q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "yahoo-public", Price: 110, Time: now}
	a := q
	a.Price = 100
	a.Time = now.Add(-time.Hour)
	f := &testFeed{quote: q, anchor: a}
	m, db := observationMonitor(t, "alpaca", f)
	m.opt.DryRun = true
	m.opt.Rules = []model.Rule{{ID: "stock", Market: "alpaca", Symbol: "QQQ", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}}
	m.opt.Feeds = map[string]Feed{"alpaca": f}
	got := m.Tick(context.Background(), now)
	stats, err := db.Stats(context.Background())
	if len(got) != 1 || got[0].Status == "triggered" || f.anchorCalls != 0 || err != nil || stats["events"] != 0 {
		t.Fatalf("public quote entered alert evaluation: %+v %+v %v", got, stats, err)
	}
}

func TestObserveValidatesQuoteAndLabelsReference(t *testing.T) {
	now := time.Now().UTC()
	for name, tc := range map[string]struct {
		market, status string
		edit           func(*model.Quote)
		err            error
	}{
		"public reference": {"alpaca", "delayed", func(q *model.Quote) { q.Feed = "yahoo-public"; q.Time = now.Add(-48 * time.Hour) }, nil},
		"stale":            {"binance", "stale", func(q *model.Quote) { q.Time = now.Add(-3 * time.Minute) }, nil},
		"market closed":    {"alpaca", "market_closed", func(q *model.Quote) {}, provider.ErrMarketClosed},
		"network":          {"binance", "unavailable", func(q *model.Quote) {}, errors.New("https://secret.invalid/TOPSECRET")},
		"identity":         {"binance", "unavailable", func(q *model.Quote) { q.Symbol = "OTHER" }, nil},
		"market":           {"binance", "unavailable", func(q *model.Quote) { q.Market = "alpaca" }, nil},
		"feed":             {"binance", "unavailable", func(q *model.Quote) { q.Feed = "" }, nil},
		"zero":             {"binance", "unavailable", func(q *model.Quote) { q.Price = 0 }, nil},
		"nan":              {"binance", "unavailable", func(q *model.Quote) { q.Price = math.NaN() }, nil},
		"infinite":         {"binance", "unavailable", func(q *model.Quote) { q.Price = math.Inf(1) }, nil},
		"future":           {"binance", "unavailable", func(q *model.Quote) { q.Time = now.Add(time.Minute) }, nil},
		"missing time":     {"binance", "unavailable", func(q *model.Quote) { q.Time = time.Time{} }, nil},
	} {
		t.Run(name, func(t *testing.T) {
			q := model.Quote{Market: tc.market, Symbol: "QQQ", Feed: "spot", Price: 100, Time: now}
			tc.edit(&q)
			m, _ := observationMonitor(t, tc.market, &testFeed{quote: q, err: tc.err})
			got := m.Observe(context.Background(), now)
			if len(got) != 1 || got[0].Status != tc.status {
				t.Fatalf("got %+v want %s", got, tc.status)
			}
			if strings.Contains(got[0].Detail, "TOPSECRET") {
				t.Fatal("leaked provider error")
			}
			if tc.status == "unavailable" || tc.status == "market_closed" {
				if got[0].Price != 0 {
					t.Fatal("invalid price exposed")
				}
			}
		})
	}
}
