package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
)

// BenchmarkEventReads covers the status poll on an on-disk database.
func BenchmarkEventReads(b *testing.B) {
	for _, count := range []int{50, 5000} {
		b.Run(fmt.Sprintf("events_%d", count), func(b *testing.B) {
			s, err := Open(filepath.Join(b.TempDir(), "events.db"))
			if err != nil {
				b.Fatal(err)
			}
			b.Cleanup(func() { s.Close() })
			ctx := context.Background()
			now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
			payload, err := json.Marshal(model.Event{
				ID: "event-NNN", RuleID: "watch-NNN-5m", Market: "alpaca", Symbol: "ABC", Feed: "iex",
				Direction: "up", Window: "5m0s", Threshold: 5, Change: 6, Price: 106, AnchorPrice: 100,
				AnchorTime: now.Add(-5 * time.Minute), QuoteTime: now, CreatedAt: now, ExpiresAt: now.Add(5 * time.Minute),
			})
			if err != nil {
				b.Fatal(err)
			}
			if _, err := s.db.ExecContext(ctx, `WITH RECURSIVE seq(i) AS (
                SELECT 1 UNION ALL SELECT i+1 FROM seq WHERE i < ?
            ) INSERT INTO events(id,payload,created,dry_run)
              SELECT 'event-'||i,replace(?, 'NNN', i),?+i,0 FROM seq`,
				count, string(payload), now.UnixNano()); err != nil {
				b.Fatal(err)
			}
			b.Run("Stats", func(b *testing.B) {
				for b.Loop() {
					stats, err := s.Stats(ctx)
					if err != nil || stats["events"] != count {
						b.Fatal(err)
					}
				}
			})
			b.Run("Recent50", func(b *testing.B) {
				for b.Loop() {
					list, err := s.RecentEvents(ctx, 50)
					if err != nil || len(list) != 50 {
						b.Fatal(err)
					}
				}
			})

		})
	}
}
