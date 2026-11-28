package monitor

import (
	"context"
	"errors"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type testFeed struct {
	quote, anchor            model.Quote
	latestCalls, anchorCalls int
	err                      error
}

func (f *testFeed) Latest(context.Context, string) (model.Quote, error) {
	f.latestCalls++
	return f.quote, f.err
}
func (f *testFeed) Anchor(context.Context, string, time.Time, time.Duration) (model.Quote, error) {
	f.anchorCalls++
	return f.anchor, nil
}

type testSender struct {
	ids []string
	err error
}

func (s *testSender) Send(_ context.Context, e model.Event) error {
	s.ids = append(s.ids, e.ID)
	return s.err
}

func TestProviderErrorsDoNotLeakURLsOrCredentials(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "watch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	f := &testFeed{err: errors.New("https://server.invalid/?token=TOPSECRET")}
	m, err := New(Options{Store: db, Rules: []model.Rule{r}, Feeds: map[string]Feed{"binance": f}, DryRun: true, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	got := m.Tick(context.Background(), time.Now().UTC())
	if strings.Contains(got[0].Detail, "TOPSECRET") {
		t.Fatal("provider secret leaked into status")
	}
}

func TestSlowEarlierSymbolDoesNotMakeNextFreshQuoteLookFuture(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "slow.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	start := time.Now().UTC().Add(-10 * time.Second)
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 50, Direction: "up", ResetRatio: .8, AnchorTolerance: 2 * time.Minute, MaxPriceAge: time.Minute}
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 100, Time: time.Now().UTC()}
	a := q
	a.Time = q.Time.Add(-time.Hour)
	m, err := New(Options{Store: db, Rules: []model.Rule{r}, Feeds: map[string]Feed{"binance": &testFeed{quote: q, anchor: a}}, DryRun: true, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	got := m.Tick(context.Background(), start)
	if got[0].Status == "stale" {
		t.Fatal("quote fresh at actual fetch treated as future vs tick start")
	}
}

type delayedAnchorFeed struct {
	quote, anchor model.Quote
	delay         time.Duration
}

func (f *delayedAnchorFeed) Latest(context.Context, string) (model.Quote, error) { return f.quote, nil }
func (f *delayedAnchorFeed) Anchor(context.Context, string, time.Time, time.Duration) (model.Quote, error) {
	time.Sleep(f.delay)
	return f.anchor, nil
}

// Regression coverage for a reference request that outlives the current price.
func TestDelayedAnchorRechecksFreshnessBeforeEvent(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "late.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: 20 * time.Millisecond}
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
	a := q
	a.Time = now.Add(-time.Hour)
	a.Price = 100
	m, err := New(Options{Store: db, Rules: []model.Rule{r}, Feeds: map[string]Feed{"binance": &delayedAnchorFeed{quote: q, anchor: a, delay: 100 * time.Millisecond}}, DryRun: true, TTL: 50 * time.Millisecond, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	got := m.Tick(context.Background(), now)
	if got[0].Status == "triggered" {
		t.Fatal("stale price generated phone event after delayed historical request")
	}
	stats, err := db.Stats(context.Background())
	if err != nil || stats["events"] != 0 {
		t.Fatalf("unexpected stale event %+v %v", stats, err)
	}
}

func TestResultsIdentifySymbolAndWindowForSharedStrategies(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "labels.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	r := model.Rule{ID: "generated-id", Market: "binance", Symbol: "ETHUSDT", Window: 24 * time.Hour, Threshold: 50, Direction: "both", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Time: now, Price: 100}
	a := q
	a.Time = now.Add(-r.Window)
	m, err := New(Options{Store: db, Rules: []model.Rule{r}, Feeds: map[string]Feed{"binance": &testFeed{quote: q, anchor: a}}, DryRun: true, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	got := m.Tick(context.Background(), now)
	if got[0].Symbol != r.Symbol || got[0].Market != r.Market || got[0].Window != r.Window.String() {
		t.Fatalf("shared strategy result lost identity %+v", got)
	}
}

func TestTickFetchesSharedPriceAndOnlyEnqueuesOnce(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	db, err := store.Open(filepath.Join(t.TempDir(), "watch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rule := model.Rule{ID: "btc-hour", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "both", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: 2 * time.Minute, MaxPriceAge: time.Minute}
	q := model.Quote{Market: "binance", Symbol: "BTCUSDT", Feed: "spot", Price: 110, Time: now}
	a := q
	a.Time = now.Add(-time.Hour)
	a.Price = 100
	feed := &testFeed{quote: q, anchor: a}
	sender := &testSender{}
	m, err := New(Options{Store: db, Rules: []model.Rule{rule}, Feeds: map[string]Feed{"binance": feed}, Sender: sender, TTL: 5 * time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	results := m.Tick(ctx, now)
	if len(results) != 1 || results[0].Status != "triggered" {
		t.Fatalf("results %+v", results)
	}
	if len(sender.ids) != 0 {
		t.Fatal("network delivery must not block collection tick")
	}
	if err = m.Deliver(ctx, now); err != nil {
		t.Fatal(err)
	}
	if len(sender.ids) != 1 {
		t.Fatalf("send count %d", len(sender.ids))
	}
	m.Tick(ctx, now.Add(time.Second))
	if err = m.Deliver(ctx, now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if len(sender.ids) != 1 {
		t.Fatal("duplicate webhook")
	}
}

func TestTickRejectsStalePriceBeforePersistence(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "watch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	f := &testFeed{quote: model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now.Add(-time.Hour)}}
	m, err := New(Options{Store: db, Rules: []model.Rule{r}, Feeds: map[string]Feed{"binance": f}, DryRun: true, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	results := m.Tick(context.Background(), now)
	if results[0].Status != "stale" {
		t.Fatalf("unexpected result %+v", results)
	}
	stats, err := db.Stats(context.Background())
	if err != nil || stats["quotes"] != 0 {
		t.Fatalf("stale price polluted history %v %v", stats, err)
	}
}

func TestDefaultFailedWebhookIsNotRepeated(t *testing.T) {
	now := time.Now().UTC()
	db, err := store.Open(filepath.Join(t.TempDir(), "watch.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
	a := q
	a.Time = now.Add(-time.Hour)
	a.Price = 100
	sender := &testSender{err: errors.New("connection timeout")}
	m, err := New(Options{Store: db, Rules: []model.Rule{r}, Feeds: map[string]Feed{"binance": &testFeed{quote: q, anchor: a}}, Sender: sender, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	m.Tick(context.Background(), now)
	if err = m.Deliver(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	m.Deliver(context.Background(), now.Add(31*time.Second))
	if len(sender.ids) != 1 {
		t.Fatalf("ambiguous telephone request repeated %d", len(sender.ids))
	}
}
