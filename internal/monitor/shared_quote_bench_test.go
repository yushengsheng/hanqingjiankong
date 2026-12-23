package monitor

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/provider"
	"marketwatch/internal/store"
)

type sharedQuoteBenchmarkFeed struct{}

func (sharedQuoteBenchmarkFeed) Latest(_ context.Context, symbol string) (model.Quote, error) {
	return model.Quote{Market: "alpaca", Symbol: symbol, Feed: model.BinanceStockMidpointFeed, Price: 100, Bid: 100, Ask: 100, Time: time.Now().UTC(), Phase: "O", TradingStatus: "TRADING_RESUMED"}, nil
}
func (sharedQuoteBenchmarkFeed) Anchor(context.Context, string, time.Time, time.Duration) (model.Quote, error) {
	return model.Quote{}, provider.ErrNoHistory
}

func BenchmarkTickSharedQuote(b *testing.B) {
	for _, ready := range []bool{false, true} {
		state := "warming"
		if ready {
			state = "observed"
		}
		for _, count := range []int{1, 10, 100} {
			b.Run(fmt.Sprintf("%s/%d", state, count), func(b *testing.B) {
				db, err := store.Open(filepath.Join(b.TempDir(), "monitor.db"))
				if err != nil {
					b.Fatal(err)
				}
				defer db.Close()
				rules := make([]model.Rule, count)
				now := time.Now().UTC()
				for i := range rules {
					rules[i] = model.Rule{ID: fmt.Sprintf("r%d", i), Market: "alpaca", Symbol: fmt.Sprintf("STOCK%d", i/10), Window: time.Hour, Threshold: 50, Direction: "both", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
				}
				if ready {
					anchors := []model.Quote{}
					for i := 0; i < count; i += 10 {
						anchors = append(anchors, model.Quote{Market: "alpaca", Symbol: rules[i].Symbol, Feed: model.BinanceStockMidpointFeed, Time: now.Add(-time.Hour), Price: 100, Bid: 100, Ask: 100})
					}
					if err = db.PutQuotes(context.Background(), anchors); err != nil {
						b.Fatal(err)
					}
				}
				m, err := New(Options{Store: db, Rules: rules, Feeds: map[string]Feed{"alpaca": sharedQuoteBenchmarkFeed{}}, DryRun: true, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, RetryInterval: time.Second, MaxAttempts: 1, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
				if err != nil {
					b.Fatal(err)
				}
				m.lastPrune = now
				expected := "warming_up"
				if ready {
					expected = "observed"
				}
				b.ReportAllocs()
				for b.Loop() {
					results := m.Tick(context.Background(), time.Now().UTC())
					if len(results) != count {
						b.Fatal("incomplete monitor results")
					}
					for _, result := range results {
						if result.Status != expected {
							b.Fatalf("unexpected synthetic result state %s", result.Status)
						}
					}
				}
			})
		}
	}
}
