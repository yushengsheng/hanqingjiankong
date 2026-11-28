package stockradar

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/extreme"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
)

type recorderFunc func(context.Context, model.Event) error

func (f recorderFunc) RecordEvent(ctx context.Context, e model.Event) error { return f(ctx, e) }

func TestAlertRecordsExactCashIdentityAndRetriesFailedRecord(t *testing.T) {
	ctx := context.Background()
	start := time.Now().Truncate(time.Millisecond).Add(-5 * time.Minute)
	cfg := extreme.DefaultConfig()
	cfg.WebhookID = "never-route-to-webhook"
	var got []model.Event
	var s *Scanner
	s = New("", nil, func() extreme.Config {
		_ = s.List("", 0, 1) // callback must not run under scanner lock
		return cfg
	}, recorderFunc(func(_ context.Context, e model.Event) error {
		_ = s.Status() // recorder can call back into scanner and config
		got = append(got, e)
		if len(got) == 1 {
			return errors.New("fixture rejects first attempt")
		}
		return nil
	}), nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"BRK/B","tradability":"BUY_SELL"}]}`), start); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	for i := 0; i <= 10; i++ {
		ts := start.Add(time.Duration(i) * 30 * time.Second)
		p := "100"
		if i == 10 {
			p = "125"
		}
		s.ingest(priceFrame("BRK/B", p, "O", ts.UnixMilli()), ts)
	}
	now := start.Add(5 * time.Minute)
	if !s.statusAt(now).AlertsReady {
		t.Fatal("recorder readiness was not reflected in status")
	}
	s.evaluate(ctx, now)
	s.evaluate(ctx, now.Add(time.Second))
	s.evaluate(ctx, now.Add(2*time.Second))
	if len(got) != 2 {
		t.Fatalf("want failed attempt, successful retry and suppression; got %d", len(got))
	}
	for _, e := range got {
		if e.Market != Market || e.Feed != Feed || e.RuleID != "extreme-binance_stocks-BRK/B-5m" || e.WebhookID != "" || e.Window != "5m0s" || e.Direction != "up" || e.AnchorPrice != 100 || !e.AnchorTime.Equal(start) || !e.QuoteTime.Equal(now) || e.Price != 125 || e.Change != 25 || e.Threshold != cfg.Threshold5m || e.ExpiresAt.Sub(e.CreatedAt) != 5*time.Minute || e.ID == "" {
			t.Fatalf("incorrect event contract: %+v", e)
		}
	}
	muted := s.Status()
	if muted.Config.WebhookID != "" {
		t.Fatal("stock notification config exposes webhook binding")
	}
}

func TestAlertReadinessRequiresRecorder(t *testing.T) {
	s := New("", nil, nil, nil, nil)
	if s.Status().AlertsReady {
		t.Fatal("scanner without a recorder reported notification support")
	}
}

func TestQueuedOfferRejectsChangedAnchorOrListingIdentity(t *testing.T) {
	for _, change := range []string{"anchor", "listing", "reactivation"} {
		t.Run(change, func(t *testing.T) {
			now := time.Now().Truncate(time.Millisecond)
			start := now.Add(-5 * time.Minute)
			s := New("", nil, nil, nil, nil)
			loadTestCatalog(t, s, start)
			s.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
			s.ingest(priceFrame("AAPL", "125", "O", now.UnixMilli()), now)
			offers := s.alertOffers(now, time.Hour, [len(windows)]float64{10, 20, 30, 50})
			if len(offers) != 1 || !s.offerCurrent(offers[0], time.Hour, now) {
				t.Fatalf("expected one valid offer, got %+v", offers)
			}
			o := offers[0]
			switch change {
			case "anchor":
				// Leave the current quote exactly as it was but replace the
				// same-time anchor with another qualifying price.
				s.entries["AAPL"].short.data[0].price = 101
			case "listing":
				relisted := *s.entries["AAPL"]
				relisted.Listed = start.Add(-time.Second).UnixMilli()
				s.entries["AAPL"] = &relisted
			case "reactivation":
				s.entries["AAPL"].quoteAfter = start.Add(-time.Second).UnixMilli()
			}
			if s.offerCurrent(o, time.Hour, now) {
				t.Fatal("previous offer survived a change to its source fingerprint")
			}
		})
	}
}

func TestCommitAlertRevalidatesAtScheduledDelisting(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	cutoff := now.Add(8 * time.Second)
	start := now.Add(-5 * time.Minute)
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog(fmt.Appendf(nil, `{"symbols":[{"symbol":"AAPL","delistingTime":%d}]}`, cutoff.UnixMilli()), start); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	s.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
	s.ingest(priceFrame("AAPL", "125", "O", now.UnixMilli()), now)
	offers := s.alertOffers(now, time.Hour, [len(windows)]float64{10, 20, 30, 50})
	if len(offers) != 1 {
		t.Fatalf("want one stock offer, got %d", len(offers))
	}
	o := offers[0]
	ctx := context.WithValue(context.Background(), offerContextKey{}, o)
	entered := false
	err := s.CommitAlert(ctx, o.event, time.Hour, func(validate func(time.Time) error) error {
		entered = true
		if err := validate(cutoff.Add(-time.Millisecond)); err != nil {
			t.Fatalf("validated quote rejected before delisting: %v", err)
		}
		return validate(cutoff)
	})
	if !entered || err == nil {
		t.Fatalf("stock offer must become ineligible exactly at delisting; entered=%v err=%v", entered, err)
	}
}

func TestDurableRecorderCompletionAfterDatabaseSwitchCannotRestoreSourceCooldown(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	source, err := store.Open(filepath.Join(dir, "source.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	replacement, err := store.Open(filepath.Join(dir, "replacement.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer replacement.Close()
	now := time.Now().Truncate(time.Millisecond)
	start := now.Add(-5 * time.Minute)
	active := source
	var s *Scanner
	s = New("", nil, extreme.DefaultConfig, DurableRecorder(func(ctx context.Context, e model.Event) error {
		if err := active.RecordEvent(ctx, e, false); err != nil {
			t.Fatal(err)
		}
		s.RememberRecordedAlert(e)
		if active == source {
			// Deterministically switch after durable success and before the scanner
			// receives the successful return from its old recorder call.
			active = replacement
			events, err := active.EventsSince(ctx, start)
			if err != nil {
				t.Fatal(err)
			}
			s.ReplaceCooldowns(events)
		}
		return nil
	}), nil)
	loadTestCatalog(t, s, start)
	s.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
	s.ingest(priceFrame("AAPL", "125", "O", now.UnixMilli()), now)
	s.evaluate(ctx, now)
	if events, err := source.RecentEvents(ctx, 10); err != nil || len(events) != 1 {
		t.Fatalf("source recorder did not commit: %+v, %v", events, err)
	}
	if got := s.statusAt(now).Gainers["5m"]; len(got) != 1 || got[0].Symbol != "AAPL" {
		t.Fatalf("switch discarded the quote ranking/history: %+v", got)
	}
	s.evaluate(ctx, now.Add(time.Second))
	if events, err := replacement.RecentEvents(ctx, 10); err != nil || len(events) != 1 {
		t.Fatalf("old recorder completion blocked the new Store: %+v, %v", events, err)
	}
}

func TestRestoreCooldownsWorksBeforeCatalogWithoutCallingConfig(t *testing.T) {
	ctx := context.Background()
	now := time.Now().Truncate(time.Millisecond)
	start := now.Add(-5 * time.Minute)
	for _, invalid := range []string{"", "test", "wrong-id", "wrong-feed", "wrong-market", "wrong-window", "future", "not-persisted"} {
		t.Run(fmt.Sprintf("%s", invalid), func(t *testing.T) {
			called := false
			s := New("", nil, func() extreme.Config { called = true; return extreme.DefaultConfig() }, recorderFunc(func(_ context.Context, _ model.Event) error { t.Log("emitted"); return nil }), nil)
			count := 0
			s.recorder = recorderFunc(func(context.Context, model.Event) error { count++; return nil })
			e := model.Event{ID: "live-event", RuleID: "extreme-binance_stocks-AAPL-5m", Market: Market, Feed: Feed, Symbol: "AAPL", Window: "5m0s", CreatedAt: now.Add(-time.Hour)}
			switch invalid {
			case "test":
				e.Test = true
			case "wrong-id":
				e.RuleID += "-mismatch"
			case "wrong-feed":
				e.Feed = "spot"
			case "wrong-market":
				e.Market = "binance"
			case "wrong-window":
				e.Window = "7m"
			case "future":
				e.CreatedAt = now.Add(time.Hour)
			case "not-persisted":
				e.ID = ""
			}
			s.RestoreCooldowns([]model.Event{e})
			if called {
				t.Fatal("RestoreCooldowns called the controller config")
			}
			loadTestCatalog(t, s, start)
			for i := 0; i <= 10; i++ {
				ts := start.Add(time.Duration(i) * 30 * time.Second)
				p := "100"
				if i == 10 {
					p = "125"
				}
				s.ingest(priceFrame("AAPL", p, "O", ts.UnixMilli()), ts)
			}
			s.evaluate(ctx, now)
			want := 1
			if invalid == "" {
				want = 0
			}
			if count != want {
				t.Fatalf("emitted %d, want %d", count, want)
			}
		})
	}
}
