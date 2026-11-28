package extreme

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"marketwatch/internal/model"
)

type recorderFunc func(context.Context, model.Event) error

func (f recorderFunc) RecordEvent(ctx context.Context, e model.Event) error { return f(ctx, e) }

func alertScanner(t *testing.T, rec EventRecorder) (*Scanner, time.Time) {
	t.Helper()
	now := time.Now().Truncate(time.Millisecond)
	s := NewScanner(DefaultConfig(), rec, nil)
	s.setConnected("spot", true)
	if err := s.handleSpotMessage(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	return s, now
}

func TestFailedPersistenceReleasesCooldown(t *testing.T) {
	calls := 0
	s, now := alertScanner(t, recorderFunc(func(context.Context, model.Event) error {
		calls++
		if calls == 1 {
			return errors.New("injected disk failure")
		}
		return nil
	}))
	s.sampleAndEvaluate(context.Background(), now)
	s.sampleAndEvaluate(context.Background(), now.Add(time.Second))
	if calls != 2 {
		t.Fatalf("failed write burned cooldown: calls=%d", calls)
	}
	s.sampleAndEvaluate(context.Background(), now.Add(2*time.Second))
	if calls != 2 {
		t.Errorf("committed event failed to establish cooldown: calls=%d", calls)
	}
}

func TestPersistenceReservationIsConcurrentAndOutsideScannerLock(t *testing.T) {
	entered, release := make(chan struct{}), make(chan struct{})
	var s *Scanner
	var mu sync.Mutex
	calls := 0
	rec := recorderFunc(func(context.Context, model.Event) error {
		_ = s.Status() // Deadlocks if recorder is called under scanner.mu.
		mu.Lock()
		calls++
		n := calls
		mu.Unlock()
		if n == 1 {
			close(entered)
			<-release
		}
		return nil
	})
	var now time.Time
	s, now = alertScanner(t, rec)
	done := make(chan struct{})
	go func() { defer close(done); s.sampleAndEvaluate(context.Background(), now) }()
	waitSignal(t, entered, "recorder entry outside scanner lock")
	second := make(chan struct{})
	go func() { defer close(second); s.sampleAndEvaluate(context.Background(), now.Add(time.Second)) }()
	waitSignal(t, second, "concurrent evaluation while persistence blocked")
	close(release)
	waitSignal(t, done, "persistence cleanup")
	mu.Lock()
	defer mu.Unlock()
	if calls != 1 {
		t.Errorf("reservation allowed %d duplicate writes", calls)
	}
}

func TestCooldownRestoreFiltersTestMalformedAndExpired(t *testing.T) {
	now := time.Now()
	c := DefaultConfig()
	c.Cooldown = 8 * time.Hour
	s := NewScanner(c, nil, nil)
	for _, tc := range []struct {
		name string
		e    model.Event
	}{
		{"test", model.Event{RuleID: "extreme-binance-BTCUSDT-24h", Symbol: "BTCUSDT", Window: "24h0m0s", CreatedAt: now, Test: true}},
		{"prefix_duration", model.Event{RuleID: "extreme-binance-BTCUSDT-1h", Symbol: "BTCUSDT", Window: "1h30m", CreatedAt: now}},
		{"malformed_duration", model.Event{RuleID: "extreme-binance-BTCUSDT-5m", Symbol: "BTCUSDT", Window: "5mgarbage", CreatedAt: now}},
		{"wrong_rule", model.Event{RuleID: "extreme-other", Symbol: "BTCUSDT", Window: "24h", CreatedAt: now}},
		{"invalid_symbol", model.Event{RuleID: "extreme-binance-BTC/USDT-24h", Symbol: "BTC/USDT", Window: "24h", CreatedAt: now}},
		{"future", model.Event{RuleID: "extreme-binance-BTCUSDT-24h", Symbol: "BTCUSDT", Window: "24h", CreatedAt: now.Add(time.Hour)}},
		{"expired", model.Event{RuleID: "extreme-binance-BTCUSDT-24h", Symbol: "BTCUSDT", Window: "24h", CreatedAt: now.Add(-9 * time.Hour)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s.RestoreCooldowns([]model.Event{tc.e})
			if len(s.lastAlerts) != 0 {
				t.Errorf("invalid event restored: %+v", s.lastAlerts)
			}
			clear(s.lastAlerts)
		})
	}
	live := model.Event{RuleID: "extreme-binance-BTCUSDT-24h", Symbol: "BTCUSDT", Window: "1440m", CreatedAt: now.Add(-5 * time.Hour)}
	s.RestoreCooldowns([]model.Event{live})
	if !s.lastAlerts["BTCUSDT:24h"].Equal(live.CreatedAt) {
		t.Error("valid exact duration/configured 8h restore missing")
	}
	older := live
	older.Window = "24h"
	older.CreatedAt = now.Add(-6 * time.Hour)
	s.RestoreCooldowns([]model.Event{older})
	if !s.lastAlerts["BTCUSDT:24h"].Equal(live.CreatedAt) {
		t.Error("merge replaced newest cooldown")
	}
}

func TestReplaceCooldownsClearsOldDatabaseState(t *testing.T) {
	now := time.Now()
	s := NewScanner(DefaultConfig(), nil, nil)
	old := model.Event{RuleID: "extreme-binance-BTCUSDT-24h", Symbol: "BTCUSDT", Window: "24h0m0s", CreatedAt: now.Add(-time.Minute)}
	s.RestoreCooldowns([]model.Event{old})
	s.reservations["BTCUSDT:24h"] = "old-generation"
	next := model.Event{RuleID: "extreme-binance_futures-ETHUSDT-1h", Symbol: "ETHUSDT", Window: "60m", CreatedAt: now.Add(-time.Minute)}
	s.ReplaceCooldowns([]model.Event{next})
	if len(s.lastAlerts) != 1 || !s.lastAlerts["ETHUSDT:1h"].Equal(next.CreatedAt) {
		t.Errorf("old database state survived replacement: %+v", s.lastAlerts)
	}
	if len(s.reservations) != 0 {
		t.Error("old database reservation survived replacement")
	}
}

func TestAllFourWindowCooldownsAreIndependentAndCrossMarketUnified(t *testing.T) {
	rec := &mockRecorder{}
	s, now := alertScanner(t, rec)
	s.setConnected("futures", true)
	_ = s.handleFuturesMessage(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.UnixMilli()))
	for _, coin := range s.coins {
		coin.History = []PricePoint{{Time: now.Unix() - 14400, Price: 100}, {Time: now.Unix() - 3600, Price: 100}, {Time: now.Unix() - 300, Price: 100}}
	}
	s.sampleAndEvaluate(context.Background(), now)
	counts := map[string]int{}
	for _, e := range rec.events {
		counts[parseWindowName(e.Window)]++
	}
	for _, w := range []string{"5m", "1h", "4h", "24h"} {
		if counts[w] != 1 {
			t.Errorf("%s should have exactly one cross-market event, got %d", w, counts[w])
		}
	}
	if len(s.lastAlerts) != 4 {
		t.Errorf("wanted four independent cooldown keys: %+v", s.lastAlerts)
	}
	rec.events = nil
	for _, coin := range s.coins {
		coin.Price = 300
	}
	s.sampleAndEvaluate(context.Background(), now.Add(5*time.Second))
	if len(rec.events) != 0 {
		t.Error("escalation bypassed cooldown")
	}
}
