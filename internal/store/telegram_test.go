package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func openTelegramStore(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func telegramTrigger(t *testing.T, s *Store, rule string, now time.Time, ttl time.Duration, dry bool) string {
	t.Helper()
	r, q, a := telegramQuotes(rule, now)
	event, err := s.Evaluate(t.Context(), r, q, a, now, ttl, dry)
	if err != nil || event == nil {
		t.Fatalf("expected new event, got error %v", err)
	}
	return event.ID
}

func checkTelegramStatus(t *testing.T, s *Store, id, want string) {
	t.Helper()
	var status string
	if err := s.db.QueryRow("SELECT status FROM telegram_outbox WHERE id=?", id).Scan(&status); err != nil || status != want {
		t.Fatalf("telegram status %q, want %q: %v", status, want, err)
	}
}

func TestTelegramIndependentOfWebhookAttempts(t *testing.T) {
	s := openTelegramStore(t, filepath.Join(t.TempDir(), "alerts.db"))
	ctx := t.Context()
	now := time.Now().UTC()
	enabled := s.WithTelegram("first")
	if enabled.WithTelegram("first") != enabled || s.WithTelegram("") != s {
		t.Fatal("switching generations changed another store's binding")
	}
	telegramTrigger(t, s, "before", now, time.Minute, false)
	telegramTrigger(t, enabled, "dry", now, time.Minute, true)
	live := telegramTrigger(t, enabled, "live", now, time.Minute, false)
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM telegram_outbox").Scan(&count); err != nil || count != 1 {
		t.Fatal("only new live alerts should be queued")
	}
	calls := 0
	send := func(ctx context.Context, event model.Event) model.TelegramResult {
		calls++
		if event.ID != live || event.RuleID != "live" || event.Test {
			t.Fatal("wrong Telegram snapshot")
		}
		// The sender must release the only connection before network I/O.
		readCtx, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		if jobs, err := s.Due(readCtx, now, 10); err != nil || len(jobs) != 2 {
			t.Fatalf("webhook queue unavailable while sending: %v", err)
		}
		return model.TelegramResult{Status: "accepted"}
	}
	for _, route := range []string{"", "other", "first", "first"} {
		if err := s.FinishAttempt(ctx, live, "pending", now, ""); err != nil {
			t.Fatal(err)
		}
		if err := s.DeliverTelegram(ctx, route, now, send); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("got %d sends", calls)
	}
	checkTelegramStatus(t, s, live, "accepted")
}

func TestTelegramCooldownAndExpiryAcrossReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "alerts.db")
	s := openTelegramStore(t, path).WithTelegram("first")
	ctx := t.Context()
	now := time.Now().UTC()
	first := telegramTrigger(t, s, "limited", now, time.Hour, false)
	short := telegramTrigger(t, s, "short", now, time.Minute, false)
	active := telegramTrigger(t, s, "active", now, time.Hour, false)
	if err := s.FinishAttempt(ctx, first, "failed", now, ""); err != nil {
		t.Fatal(err)
	}
	if err := s.DeliverTelegram(ctx, "first", now, func(_ context.Context, event model.Event) model.TelegramResult {
		if event.ID != first {
			t.Fatal("wrong delivery order")
		}
		return model.TelegramResult{Status: "rate_limited", RetryAfter: 2 * time.Minute}
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = openTelegramStore(t, path)
	if err := s.ResetTelegram(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	calls := 0
	deliver := func(d time.Duration) {
		t.Helper()
		if err := s.DeliverTelegram(ctx, "first", now.Add(d), func(_ context.Context, event model.Event) model.TelegramResult {
			calls++
			if event.ID != active {
				t.Fatal("unexpected event after cooldown")
			}
			return model.TelegramResult{Status: "accepted"}
		}); err != nil {
			t.Fatal(err)
		}
	}
	deliver(90 * time.Second)
	checkTelegramStatus(t, s, short, "expired")
	checkTelegramStatus(t, s, first, "retryable")
	checkTelegramStatus(t, s, active, "pending")
	deliver(121 * time.Second)
	deliver(15 * time.Minute)
	checkTelegramStatus(t, s, active, "accepted")
	checkTelegramStatus(t, s, first, "expired")
	if calls != 1 {
		t.Fatalf("got %d sends", calls)
	}
}

func TestTelegramInterruptedAndAmbiguousDeliveryNotReplayed(t *testing.T) {
	s := openTelegramStore(t, filepath.Join(t.TempDir(), "alerts.db")).WithTelegram("first")
	ctx := t.Context()
	now := time.Now().UTC()
	first := telegramTrigger(t, s, "interrupted", now, time.Minute, false)
	if _, err := s.db.Exec("UPDATE telegram_outbox SET status='sending' WHERE id=?", first); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetTelegram(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	checkTelegramStatus(t, s, first, "unknown")
	second := telegramTrigger(t, s, "retry", now, time.Minute, false)
	calls := 0
	for _, offset := range []time.Duration{0, 10, 16, 40} {
		if err := s.DeliverTelegram(ctx, "first", now.Add(offset*time.Second), func(_ context.Context, event model.Event) model.TelegramResult {
			calls++
			if event.ID != second || (offset != 0 && offset != 16) {
				t.Fatal("unexpected repeat")
			}
			if offset == 0 {
				return model.TelegramResult{Status: "retryable"}
			}
			return model.TelegramResult{Status: "unknown"}
		}); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 2 {
		t.Fatalf("got %d attempts", calls)
	}
	checkTelegramStatus(t, s, second, "unknown")
}

func TestTelegramCancellationAndRetention(t *testing.T) {
	s := openTelegramStore(t, filepath.Join(t.TempDir(), "alerts.db")).WithTelegram("first")
	ctx := t.Context()
	old := time.Now().UTC().Add(-100 * 24 * time.Hour)
	fenced := telegramTrigger(t, s, "retired", old, time.Minute, false)
	changed := telegramTrigger(t, s, "changed", old, time.Minute, false)
	disabled := telegramTrigger(t, s, "off", old, time.Minute, false)
	if _, err := s.db.Exec("UPDATE telegram_outbox SET status='retryable' WHERE id=?", fenced); err != nil {
		t.Fatal(err)
	}
	if err := s.FenceNotifications(ctx, func(e model.Event) bool { return e.ID == fenced }); err != nil {
		t.Fatal(err)
	}
	checkTelegramStatus(t, s, fenced, "cancelled")
	checkTelegramStatus(t, s, changed, "pending")
	if err := s.ResetTelegram(ctx, "second"); err != nil {
		t.Fatal(err)
	}
	checkTelegramStatus(t, s, changed, "cancelled")
	checkTelegramStatus(t, s, disabled, "cancelled")
	unknown := telegramTrigger(t, s, "unknown", old, time.Minute, false)
	if err := s.DeliverTelegram(ctx, "first", old, func(context.Context, model.Event) model.TelegramResult {
		return model.TelegramResult{Status: "unknown"}
	}); err != nil {
		t.Fatal(err)
	}
	off := telegramTrigger(t, s, "disabled", old, time.Minute, false)
	if err := s.ResetTelegram(ctx, ""); err != nil {
		t.Fatal(err)
	}
	checkTelegramStatus(t, s, off, "cancelled")
	if jobs, err := s.Due(ctx, old, 10); err != nil || len(jobs) != 4 {
		t.Fatal("reset Telegram must not cancel webhook notifications")
	}
	last := telegramTrigger(t, s, "last", old, time.Minute, false)
	if err := s.FenceNotifications(ctx, func(model.Event) bool { return true }); err != nil {
		t.Fatal(err)
	}
	checkTelegramStatus(t, s, last, "cancelled")
	if err := s.Prune(ctx, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	checkTelegramStatus(t, s, unknown, "unknown")
	var count int
	if err := s.db.QueryRow("SELECT count(*) FROM telegram_outbox").Scan(&count); err != nil || count != 1 {
		t.Fatalf("wrong Telegram retention: %d (%v)", count, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM events WHERE id=?", unknown).Scan(&count); err != nil || count != 1 {
		t.Fatal("lost event with unknown Telegram outcome")
	}
}

func telegramQuotes(rule string, now time.Time) (model.Rule, model.Quote, model.Quote) {
	r := model.Rule{ID: rule, WebhookID: "desk", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, MaxPriceAge: time.Minute}
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
	a := q
	a.Price, a.Time = 100, now.Add(-r.Window)
	return r, q, a
}

func TestQueueFailureRollsBackWholeAlert(t *testing.T) {
	s := openTelegramStore(t, filepath.Join(t.TempDir(), "alerts.db")).WithTelegram("first")
	if _, err := s.db.Exec(`CREATE TRIGGER reject_telegram BEFORE INSERT ON telegram_outbox
		BEGIN SELECT RAISE(ABORT, 'simulate queue failure'); END`); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	r, q, a := telegramQuotes("one", now)
	if e, err := s.Evaluate(t.Context(), r, q, a, now, time.Hour, false); err == nil || e != nil {
		t.Fatal("expected queue failure")
	}
	const query = `SELECT (SELECT count(*) FROM events) + (SELECT count(*) FROM rule_state)
		+ (SELECT count(*) FROM outbox) + (SELECT count(*) FROM telegram_outbox)`
	var rows int
	if err := s.db.QueryRow(query).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("partial alert persisted: %d rows, %v", rows, err)
	}
	if _, err := s.db.Exec("DROP TRIGGER reject_telegram"); err != nil {
		t.Fatal(err)
	}
	id := telegramTrigger(t, s, r.ID, now, time.Hour, false)
	checkTelegramStatus(t, s, id, "pending")
}
