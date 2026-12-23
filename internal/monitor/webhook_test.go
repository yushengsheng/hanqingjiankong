package monitor

import (
	"context"
	"errors"
	"testing"
	"time"

	"marketwatch/internal/model"
)

type stoppingSender struct {
	cancel context.CancelFunc
	err    error
	calls  int
}

func (s *stoppingSender) Send(context.Context, model.Event) error {
	s.calls++
	s.cancel()
	return s.err
}

func TestWebhookCancellationAtAcknowledgment(t *testing.T) {
	for _, tc := range []struct {
		name               string
		before             bool
		sendErr            error
		wantCalls, wantDue int
	}{
		{"before send", true, nil, 0, 1},
		{"interrupted send", false, context.Canceled, 1, 1},
		{"accepted before shutdown", false, nil, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			now := time.Now().UTC()
			q := model.Quote{Market: "binance", Symbol: "QQQ", Feed: model.BinanceSpotFeed, Time: now, Price: 110}
			a := q
			a.Time, a.Price = now.Add(-time.Hour), 100
			m, db := observationMonitor(t, q.Market, &testFeed{quote: q, anchor: a})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			sender := &stoppingSender{cancel: cancel, err: tc.sendErr}
			m.opt.Sender, m.opt.MaxAttempts = sender, 2
			m.opt.Rules = []model.Rule{{ID: "rule", Market: q.Market, Symbol: q.Symbol, Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, MaxPriceAge: time.Minute}}
			if m.Tick(t.Context(), now)[0].Status != "triggered" {
				t.Fatal("missing synthetic event")
			}
			if tc.before {
				cancel()
			}
			err := m.Deliver(ctx, now)
			if tc.wantDue > 0 && !errors.Is(err, context.Canceled) {
				t.Fatal("lost request cancellation")
			}
			// Inspect after the 30 second claim has expired, but before the event expires.
			jobs, readErr := db.Due(t.Context(), now.Add(31*time.Second), 20)
			if readErr != nil || len(jobs) != tc.wantDue || sender.calls != tc.wantCalls || (tc.wantDue == 0 && err != nil) {
				t.Fatalf("sent %d, due %d, delivery error %v", sender.calls, len(jobs), err)
			}
		})
	}
}
