package store

import (
	"context"
	"marketwatch/internal/model"
	"math"
	"path/filepath"
	"testing"
	"time"
)

func TestHistoricalReferenceRequiresRealBoundedTimestamp(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	target := time.Now().UTC().Truncate(time.Second).Add(-time.Hour)
	quotes := []model.Quote{{Market: "binance", Symbol: "BTCUSDT", Feed: "spot", Price: 100, Time: target.Add(-time.Minute)}, {Market: "binance", Symbol: "BTCUSDT", Feed: "spot", Price: 999, Time: target.Add(time.Second)}}
	if err = s.PutQuotes(ctx, quotes); err != nil {
		t.Fatal(err)
	}
	a, err := s.Anchor(ctx, "binance", "BTCUSDT", "spot", target, 2*time.Minute)
	if err != nil || a.Price != 100 {
		t.Fatalf("must not use future quote: %+v %v", a, err)
	}
	if _, err = s.Anchor(ctx, "binance", "BTCUSDT", "spot", target, 30*time.Second); err == nil {
		t.Fatal("must reject stale historical anchor")
	}
	if _, err = s.Anchor(ctx, "binance", "BTCUSDT", "other-feed", target, 2*time.Minute); err == nil {
		t.Fatal("must not mix feeds")
	}
	if err = s.Prune(ctx, target.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Anchor(ctx, "binance", "BTCUSDT", "spot", target, 2*time.Minute); err == nil {
		t.Fatal("pruned history remains")
	}
}

func TestStockAnchorsRequireSpreadQualifiedHistory(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "stock.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	feed := model.BinanceStockMidpointFeed
	// Simulate a real row written by a previous release with no bid/ask proof.
	if _, err := s.db.ExecContext(ctx, "INSERT INTO quotes(market,symbol,feed,ts,price) VALUES('alpaca','IVV',?,?,?)", feed, now.UnixNano(), 727.075); err != nil {
		t.Fatal(err)
	}
	a := model.Quote{Market: "alpaca", Symbol: "IVV", Feed: feed, Bid: 99.5, Ask: 100.5, Price: 100, Time: now.Add(-time.Second)}
	if err := s.PutQuotes(ctx, []model.Quote{a}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Anchor(ctx, a.Market, a.Symbol, a.Feed, now, time.Minute)
	if err != nil || got.Price != a.Price || got.Feed != feed || !got.Time.Equal(a.Time) {
		t.Fatalf("public-feed anchor = %+v, %v", got, err)
	}
	var old float64
	if err := s.db.QueryRowContext(ctx, "SELECT price FROM quotes WHERE market='alpaca' AND symbol='IVV' AND feed=? AND ts=?", feed, now.UnixNano()).Scan(&old); err != nil || old != 727.075 {
		t.Fatalf("unqualified row changed: %v %v", old, err)
	}
}

func TestOutboxAttemptsSurviveCrashAndExpire(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "send.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, Cooldown: time.Hour, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	a := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 100, Time: now.Add(-time.Hour)}
	q := a
	q.Time = now
	q.Price = 110
	e, err := s.Evaluate(ctx, r, q, a, now, 5*time.Minute, false)
	if err != nil || e == nil {
		t.Fatal(err)
	}
	claimed, err := s.BeginAttempt(ctx, e.ID, now, 1)
	if err != nil || !claimed {
		t.Fatalf("first claim %v %v", claimed, err)
	}
	claimed, err = s.BeginAttempt(ctx, e.ID, now, 1)
	if err != nil || claimed {
		t.Fatalf("must not send twice %v %v", claimed, err)
	}
	jobs, err := s.Due(ctx, now.Add(time.Minute), 10)
	if err != nil || len(jobs) != 1 || jobs[0].Attempts != 1 {
		t.Fatalf("recover attempts %+v %v", jobs, err)
	}
	if err = s.FinishAttempt(ctx, e.ID, "failed", time.Time{}, "ambiguous send; retry disabled"); err != nil {
		t.Fatal(err)
	}
	jobs, err = s.Due(ctx, now.Add(2*time.Minute), 10)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("terminal failed requeued %+v %v", jobs, err)
	}
}

func TestOutboxPendingExpiresWithoutSend(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "expire.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	a := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 100, Time: now.Add(-time.Hour)}
	q := a
	q.Time = now
	q.Price = 110
	if _, err = s.Evaluate(ctx, r, q, a, now, time.Minute, false); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Due(ctx, now.Add(time.Minute), 10)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("expired job %+v %v", jobs, err)
	}
}

func TestDataQualityDryRunRearmAndIndependentDirections(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "quality.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "both", ResetRatio: .8, Cooldown: time.Hour, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	base := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 100, Time: now.Add(-time.Hour)}
	q := base
	q.Time = now
	q.Price = 110
	for _, price := range []float64{0, -1, math.NaN(), math.Inf(1)} {
		bad := q
		bad.Price = price
		if _, err = s.Evaluate(ctx, r, bad, base, now, time.Minute, true); err == nil {
			t.Fatalf("accepted invalid price %v", price)
		}
	}
	badRule := r
	badRule.ResetRatio = math.NaN()
	if _, err = s.Evaluate(ctx, badRule, q, base, now, time.Minute, true); err != ErrInvalidData {
		t.Fatal("accepted invalid reset ratio")
	}
	stale := q
	stale.Time = now.Add(-2 * time.Minute)
	if _, err = s.Evaluate(ctx, r, stale, base, now, time.Minute, true); err == nil {
		t.Fatal("stale quote accepted")
	}
	future := base
	future.Time = future.Time.Add(time.Second)
	if _, err = s.Evaluate(ctx, r, q, future, now, time.Minute, true); err == nil {
		t.Fatal("future anchor accepted")
	}
	e, err := s.Evaluate(ctx, r, q, base, now, time.Minute, true)
	if err != nil || e == nil {
		t.Fatalf("dry event %v %v", e, err)
	}
	jobs, err := s.Due(ctx, now, 10)
	if err != nil || len(jobs) != 0 {
		t.Fatal("dry run enqueued telephone request")
	}
	// A changed feed must not inherit active state from the previous price source.
	q.Feed = "another"
	base.Feed = "another"
	q.Time = q.Time.Add(time.Second)
	base.Time = base.Time.Add(time.Second)
	e, err = s.Evaluate(ctx, r, q, base, now.Add(time.Second), time.Minute, true)
	if err != nil || e == nil {
		t.Fatalf("changed feed must have isolated state %v %v", e, err)
	}
	// Downward entry can trigger while the upward direction is cooling down.
	q.Price = 90
	q.Time = q.Time.Add(time.Second)
	base.Time = base.Time.Add(time.Second)
	e, err = s.Evaluate(ctx, r, q, base, now.Add(2*time.Second), time.Minute, true)
	if err != nil || e == nil || e.Direction != "down" {
		t.Fatalf("reverse direction suppressed %v %v", e, err)
	}
}

func TestRecoveryNeedsCooldownBeforeNewCall(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "rearm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, Cooldown: time.Hour, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	run := func(at time.Time, price float64) *model.Event {
		t.Helper()
		q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: price, Time: at}
		a := q
		a.Time = at.Add(-time.Hour)
		a.Price = 100
		e, err := s.Evaluate(ctx, r, q, a, at, time.Minute, false)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	if run(now, 110) == nil {
		t.Fatal("missing first trigger")
	}
	if run(now.Add(time.Minute), 101) != nil {
		t.Fatal("recovery triggered")
	}
	if run(now.Add(2*time.Minute), 110) != nil {
		t.Fatal("cooldown ignored")
	}
	if run(now.Add(time.Hour), 110) == nil {
		t.Fatal("failed to rearm after recovery and cooldown")
	}
}

func TestDuplicateOrOlderTickDoesNotResetActiveState(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "old.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
	a := q
	a.Time = now.Add(-time.Hour)
	a.Price = 100
	if e, err := s.Evaluate(ctx, r, q, a, now, time.Minute, false); err != nil || e == nil {
		t.Fatalf("first %v %v", e, err)
	}
	q.Time = now.Add(-time.Second)
	q.Price = 100
	a.Time = q.Time.Add(-time.Hour)
	if e, err := s.Evaluate(ctx, r, q, a, now, time.Minute, false); err != nil || e != nil {
		t.Fatal("older tick changed state")
	}
	q.Time = now.Add(time.Second)
	q.Price = 110
	a.Time = q.Time.Add(-time.Hour)
	if e, err := s.Evaluate(ctx, r, q, a, now.Add(time.Second), time.Minute, false); err != nil || e != nil {
		t.Fatal("older recovery tick rearmed active event")
	}
}

func TestFenceStopsObsoleteWebhook(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "cancel.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now().UTC()
	r := model.Rule{ID: "r", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
	a := q
	a.Time = now.Add(-time.Hour)
	a.Price = 100
	if e, err := s.Evaluate(ctx, r, q, a, now, time.Minute, false); err != nil || e == nil {
		t.Fatalf("first %v %v", e, err)
	}
	if err = s.FenceNotifications(ctx, func(model.Event) bool { return true }); err != nil {
		t.Fatal(err)
	}
	jobs, err := s.Due(ctx, now, 10)
	if err != nil || len(jobs) != 0 {
		t.Fatalf("obsolete call remains: %+v %v", jobs, err)
	}
}

func TestTriggerIsPersistentAndDoesNotRepeat(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "watch.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	rule := model.Rule{ID: "btc-1h", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "both", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: 2 * time.Minute, MaxPriceAge: 2 * time.Minute}
	anchor := model.Quote{Market: "binance", Symbol: "BTCUSDT", Feed: "spot", Price: 100, Time: now.Add(-time.Hour)}
	quote := anchor
	quote.Time = now
	quote.Price = 105
	event, err := s.Evaluate(ctx, rule, quote, anchor, now, 5*time.Minute, false)
	if err != nil || event == nil {
		t.Fatalf("expected inclusive threshold event, event=%v err=%v", event, err)
	}
	if event.Direction != "up" || event.Change < 4.999999 {
		t.Fatalf("unexpected event: %+v", event)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	quote.Time = now.Add(time.Second)
	anchor.Time = anchor.Time.Add(time.Second)
	again, err := s.Evaluate(ctx, rule, quote, anchor, now.Add(time.Second), 5*time.Minute, false)
	if err != nil || again != nil {
		t.Fatalf("restart must not repeat, event=%v err=%v", again, err)
	}
	jobs, err := s.Due(ctx, now.Add(time.Second), 10)
	if err != nil || len(jobs) != 1 {
		t.Fatalf("atomic outbox expected1 got%v err%v", jobs, err)
	}
	if jobs[0].Event.ID != event.ID {
		t.Fatal("outbox event id changed")
	}
}
