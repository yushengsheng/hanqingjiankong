package store

import (
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func BenchmarkPollStorage(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "quotes.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ctx := b.Context()
	now := time.Unix(1800000000, 0)
	a := model.Quote{Market: "binance", Symbol: "EXAMPLE", Feed: "spot", Time: now.Add(-time.Hour), Price: 100}
	q := a
	q.Time = now
	q.Price = 101
	r := model.Rule{ID: "example", Market: q.Market, Symbol: q.Symbol, Window: time.Hour, Threshold: 5,
		Direction: "both", ResetRatio: .8, MaxPriceAge: time.Minute}
	if err := s.PutQuotes(ctx, []model.Quote{a}); err != nil {
		b.Fatal(err)
	}
	b.Run("Anchor", func(b *testing.B) {
		for b.Loop() {
			if got, err := s.Anchor(ctx, a.Market, a.Symbol, a.Feed, a.Time, time.Minute); err != nil || got.Price != a.Price {
				b.Fatal(got, err)
			}
		}
	})
	b.Run("Put", func(b *testing.B) {
		for b.Loop() {
			q.Time = q.Time.Add(time.Nanosecond)
			if err := s.PutQuotes(ctx, []model.Quote{q}); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("Evaluate", func(b *testing.B) {
		for b.Loop() {
			q.Time = q.Time.Add(time.Nanosecond)
			a.Time = q.Time.Add(-r.Window)
			if e, err := s.Evaluate(ctx, r, q, a, q.Time, time.Minute, false); err != nil || e != nil {
				b.Fatal(e, err)
			}
		}
	})
}

func BenchmarkQueueHistory(b *testing.B) {
	s, err := Open(filepath.Join(b.TempDir(), "queue.db"))
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ctx := b.Context()
	now := time.Now()
	if _, err = s.db.ExecContext(ctx, `WITH RECURSIVE seq(i) AS (
		SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i<50000
	) INSERT INTO events(id,payload,created,dry_run) SELECT 'event-'||i,'{}',?+i,0 FROM seq`, now.UnixNano()); err != nil {
		b.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, `INSERT INTO outbox(id,payload,status,next_at,expires)
		SELECT id, payload, 'accepted', created, created FROM events;
		INSERT INTO telegram_outbox(id,route,status,next_at,expires)
		SELECT id,'test','accepted',created,created FROM events;`); err != nil {
		b.Fatal(err)
	}
	b.Run("Prune", func(b *testing.B) {
		for b.Loop() {
			if err := s.Prune(ctx, now); err != nil {
				b.Fatal(err)
			}
		}
	})
	if _, err = s.db.ExecContext(ctx, "UPDATE outbox SET status='pending' WHERE rowid <= 5000"); err != nil {
		b.Fatal(err)
	}
	b.Run("Due", func(b *testing.B) {
		for b.Loop() {
			if jobs, err := s.Due(ctx, now, 20); err != nil || len(jobs) != 0 {
				b.Fatal(err)
			}
		}
	})
}
