package monitor

import (
	"context"
	"database/sql"
	"errors"
	"marketwatch/internal/model"
	"marketwatch/internal/provider"
	"math"
	"testing"
	"time"
)

func TestStockObserveRejectsInvalidMidpointAndReportsEmptyDisconnect(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		name   string
		edit   func(*model.Quote)
		err    error
		status string
	}{
		{"missing BBO", func(q *model.Quote) { q.Bid = 0 }, nil, "unavailable"},
		{"crossed", func(q *model.Quote) { q.Bid = 112 }, nil, "unavailable"},
		{"not midpoint", func(q *model.Quote) { q.Price = 111 }, nil, "unavailable"},
		{"future stock", func(q *model.Quote) { q.Time = now.Add(time.Second) }, nil, "unavailable"},
		{"old stock", func(q *model.Quote) { q.Time = now.Add(-45 * time.Second) }, nil, "stale"},
		{"nan BBO", func(q *model.Quote) { q.Ask = math.NaN() }, nil, "unavailable"},
		{"no quote disconnect", func(q *model.Quote) { *q = model.Quote{} }, provider.ErrStreamDisconnected, "disconnected"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := model.Quote{Market: "alpaca", Symbol: "QQQ", Feed: "binance-stock-midpoint", Price: 110, Bid: 109, Ask: 111, Time: now}
			tc.edit(&q)
			f := &testFeed{quote: q, err: tc.err}
			m, db := observationMonitor(t, "alpaca", f)
			got := m.Observe(context.Background(), now)
			if got[0].Status != tc.status {
				t.Fatalf("%+v", got)
			}
			_, err := db.Anchor(context.Background(), "alpaca", "QQQ", "binance-stock-midpoint", now, time.Second)
			if !errors.Is(err, sql.ErrNoRows) {
				t.Fatal("invalid quote stored")
			}
		})
	}
}
