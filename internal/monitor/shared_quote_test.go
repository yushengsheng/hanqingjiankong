package monitor

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/store"
	"modernc.org/sqlite"
)

func TestMalformedQuoteKeepsStatusEncodable(t *testing.T) {
	now := time.Now().UTC()
	feed := &testFeed{}
	m, db := observationMonitor(t, "binance", feed)
	m.opt.DryRun = true
	m.opt.Rules = []model.Rule{{ID: "malformed", Market: "binance", Symbol: "QQQ", Window: time.Hour, MaxPriceAge: time.Minute}}
	for _, q := range []model.Quote{
		{Market: "binance", Symbol: "QQQ", Feed: model.BinanceSpotFeed, Price: math.Inf(1), Time: now},
		{Market: "binance", Symbol: "QQQ", Feed: model.BinanceSpotFeed, Price: math.NaN(), Time: now},
		{Market: "binance", Symbol: "QQQ", Feed: model.BinanceSpotFeed, Price: 99, Time: now.AddDate(10000, 0, 0)},
		{Market: "binance", Symbol: "QQQ", Feed: model.BinanceStockMidpointFeed, Price: 100, Bid: 99, Ask: math.NaN(), Time: now},
	} {
		feed.quote = q
		got := m.Tick(t.Context(), now)
		if got[0].Status != "stale" {
			t.Fatalf("malformed quote was not rejected: %+v", got[0])
		}
		if _, err := json.Marshal(got); err != nil {
			t.Errorf("rejected quote broke status response: %v", err)
		}
	}
	if stats, err := db.Stats(t.Context()); err != nil || stats["quotes"] != 0 || stats["events"] != 0 {
		t.Fatal("rejected prices affected history or alerts")
	}
}

func TestTickPersistsSharedQuoteAfterSuccessAndRetriesFailures(t *testing.T) {
	for _, failFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("first-write-fails=%t", failFirst), func(t *testing.T) {
			var writes atomic.Int32
			function := fmt.Sprintf("monitor_quote_probe_%d", time.Now().UnixNano())
			if err := sqlite.RegisterScalarFunction(function, 0, func(*sqlite.FunctionContext, []driver.Value) (driver.Value, error) {
				count := writes.Add(1)
				if failFirst && count == 1 {
					return nil, errors.New("synthetic first quote write failure")
				}
				return int64(1), nil
			}); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "monitor.db")
			db, err := store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			probe, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer probe.Close()
			if _, err = probe.Exec(`CREATE TRIGGER count_quote_writes BEFORE INSERT ON quotes BEGIN SELECT ` + function + `(); END`); err != nil {
				t.Fatal(err)
			}
			now := time.Now().UTC()
			quote := model.Quote{Market: "alpaca", Symbol: "AAPL", Feed: model.BinanceStockMidpointFeed, Price: 100, Bid: 100, Ask: 100, Time: now, Phase: "O", TradingStatus: "TRADING_RESUMED"}
			feed := &testFeed{quote: quote}
			rules := make([]model.Rule, 10)
			for i := range rules {
				rules[i] = model.Rule{ID: fmt.Sprintf("r%d", i), Market: "alpaca", Symbol: "AAPL", Window: time.Hour, Threshold: 50, Direction: "both", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
			}
			m, err := New(Options{Store: db, Rules: rules, Feeds: map[string]Feed{"alpaca": feed}, DryRun: true, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, RetryInterval: time.Second, MaxAttempts: 1, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			if err != nil {
				t.Fatal(err)
			}
			m.lastPrune = now
			results := m.Tick(context.Background(), now)
			expectedWrites := int32(1)
			if failFirst {
				expectedWrites = 2
			}
			if writes.Load() != expectedWrites {
				t.Fatalf("quote writes=%d want=%d", writes.Load(), expectedWrites)
			}
			if len(results) != 10 || feed.latestCalls != 1 {
				t.Fatal("shared-price fetch or result count changed")
			}
			for i, result := range results {
				expected := "warming_up"
				if failFirst && i == 0 {
					expected = "storage_error"
				}
				if result.Status != expected {
					t.Fatalf("rule %d status=%s want=%s", i, result.Status, expected)
				}
			}
			m.opt.Watchlist = []WatchSymbol{{Market: "alpaca", Symbol: "AAPL"}}
			results, observations := m.Poll(t.Context(), now.Add(time.Second))
			if writes.Load() != expectedWrites+1 || feed.latestCalls != 3 || observations[0].Status != "watching" {
				t.Fatal("the next poll must sample the stream twice but write its identical quote once")
			}
			for _, result := range results {
				if result.Status != "warming_up" {
					t.Fatal("retry success changed later rule behavior")
				}
			}
			counts, err := db.Stats(context.Background())
			if err != nil || counts["quotes"] != 1 || counts["events"] != 0 || counts["outbox"] != 0 {
				t.Fatal("shared quote persistence changed stored data or enqueued alerts")
			}
		})
	}
}

func TestSharedReferenceSeparatesWindowsAndEvaluatesEachCondition(t *testing.T) {
	now := time.Now().UTC()
	q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: model.BinanceStockMidpointFeed, Price: 110, Bid: 110, Ask: 110, Time: now}
	feed := &testFeed{quote: q}
	m, db := observationMonitor(t, q.Market, feed)
	m.opt.DryRun = true
	for _, id := range []string{"high", "low", "strict", "longer"} {
		m.opt.Rules = append(m.opt.Rules, model.Rule{ID: id, Market: q.Market, Symbol: q.Symbol, Window: time.Hour, Threshold: 15, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute})
	}
	m.opt.Rules[1].Threshold = 5
	m.opt.Rules[2].AnchorTolerance = time.Second
	m.opt.Rules[3].Window = 2 * time.Hour
	a := q
	a.Time, a.Price, a.Bid, a.Ask = now.Add(-time.Hour-30*time.Second), 100, 100, 100
	if err := db.PutQuotes(t.Context(), []model.Quote{a}); err != nil {
		t.Fatal(err)
	}
	results := m.Tick(t.Context(), now)
	for i, want := range []string{"observed", "triggered", "warming_up", "warming_up"} {
		if got := results[i]; got.Status != want || got.RuleID != m.opt.Rules[i].ID {
			t.Fatalf("condition %d got %s, want %s", i, got.Status, want)
		}
	}
	a.Time = now.Add(-2 * time.Hour)
	if err := db.PutQuotes(t.Context(), []model.Quote{a}); err != nil {
		t.Fatal(err)
	}
	if next := m.Tick(t.Context(), now)[3]; next.Status != "observed" || next.AnchorPrice != 100 {
		t.Fatal("a missing anchor from the previous round hid new stock history")
	}
}

func TestReferenceBackfillReplacesEarlierLookup(t *testing.T) {
	now := time.Now().UTC()
	q := model.Quote{Market: "binance", Symbol: "QQQ", Feed: model.BinanceSpotFeed, Time: now, Price: 110}
	a := q
	a.Time, a.Price = now.Add(-time.Hour), 100
	feed := &testFeed{quote: q, anchor: a}
	m, db := observationMonitor(t, q.Market, feed)
	m.opt.DryRun = true
	for _, id := range []string{"first", "strict", "last"} {
		m.opt.Rules = append(m.opt.Rules, model.Rule{ID: id, Market: q.Market, Symbol: q.Symbol, Window: time.Hour, Threshold: 50, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute})
	}
	m.opt.Rules[1].AnchorTolerance = time.Second
	a.Time, a.Price = a.Time.Add(-30*time.Second), 95
	if err := db.PutQuotes(t.Context(), []model.Quote{a}); err != nil {
		t.Fatal(err)
	}
	got := m.Tick(t.Context(), now)
	if got[0].AnchorPrice != 95 || got[1].AnchorPrice != 100 || got[2].AnchorPrice != 100 || feed.anchorCalls != 1 {
		t.Fatal("a backfilled anchor was hidden by a previous lookup")
	}
}

func TestOverflowingChangeDoesNotBreakStatusJSON(t *testing.T) {
	now := time.Now().UTC()
	q := model.Quote{Market: "binance", Symbol: "QQQ", Feed: model.BinanceSpotFeed, Time: now, Price: 110}
	a := q
	a.Time, a.Price = now.Add(-time.Hour), 1e-308
	m, db := observationMonitor(t, q.Market, &testFeed{quote: q, anchor: a})
	m.opt.Rules = []model.Rule{{ID: "overflow", Market: q.Market, Symbol: q.Symbol, Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}}
	got := m.Tick(t.Context(), now)
	if got[0].Status != "evaluation_error" || got[0].Price != q.Price || got[0].AnchorPrice != a.Price {
		t.Fatal("non-finite change did not preserve the evaluation error and source prices")
	}
	if _, err := json.Marshal(got); err != nil {
		t.Fatal(err)
	}
	if stats, err := db.Stats(t.Context()); err != nil || stats["events"] != 0 || stats["outbox"] != 0 {
		t.Fatal("invalid change generated a notification")
	}
}
