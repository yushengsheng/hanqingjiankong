package store

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func TestStockChartSamplesQualifiedMidpoints(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "stock chart #1.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Date(2026, 12, 18, 15, 4, 30, 456, time.UTC)
	start := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	boundary := now.Truncate(30 * time.Minute)
	midpoint := func(at time.Time, price float64) model.Quote {
		return model.Quote{Market: "alpaca", Symbol: "BRK.B", Feed: model.BinanceStockMidpointFeed,
			Time: at, Bid: price - .25, Ask: price + .25, Price: price}
	}
	want := []model.Quote{
		midpoint(start, 101),
		midpoint(boundary.Add(-30*time.Minute), 100),
		midpoint(boundary.Add(-time.Nanosecond), 102),
		midpoint(boundary, 103),
		midpoint(now, 104),
	}
	extra := []model.Quote{
		midpoint(now.Add(time.Nanosecond), 105),
		midpoint(start.Add(-time.Nanosecond), 106),
		midpoint(boundary.Add(-time.Minute), 107),
		midpoint(now.Add(-time.Second), 108),
		{Market: "alpaca", Symbol: "BRK.B", Feed: model.BinanceEquityPerpFeed, Time: start.Add(time.Hour), Price: 109},
	}
	other := midpoint(start.Add(2*time.Hour), 110)
	other.Symbol = "SPY"
	if err = s.PutQuotes(ctx, append(append(extra, other), want...)); err != nil {
		t.Fatal(err)
	}
	if _, err = s.db.ExecContext(ctx, "INSERT INTO quotes VALUES('alpaca','BRK.B',?,?,111)", model.BinanceStockMidpointFeed, start.Add(3*time.Hour).UnixNano()); err != nil {
		t.Fatal(err)
	}
	// The monitor can keep its one connection occupied while the chart reads
	// the committed WAL snapshot.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM quotes"); err != nil {
		t.Fatal(err)
	}
	got, err := StockChart(ctx, path, "BRK.B", now.In(time.FixedZone("UTC+10", 10*3600)))
	if err != nil || len(got) != len(want) {
		t.Fatalf("chart returned %d samples, want %d, err %v", len(got), len(want), err)
	}
	for i, q := range got {
		w := want[i]
		if !q.Time.Equal(w.Time) || q.Price != w.Price || q.Market != w.Market || q.Symbol != w.Symbol || q.Feed != w.Feed {
			t.Fatalf("sample %d = %+v, want %+v", i, q, w)
		}
	}
	if empty, err := StockChart(ctx, path, "UNKNOWN", now); err != nil || empty == nil || len(empty) != 0 {
		t.Fatalf("empty chart = %v, err %v", empty, err)
	}
}

func TestStockChartOneHourSample(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	latest := time.Date(2026, 12, 18, 15, 15, 0, 0, time.UTC)
	target := latest.Add(-time.Hour)
	for _, tc := range []struct {
		symbol string
		age    time.Duration
		count  int
	}{
		{"EXACT", 0, 4},
		{"LIMIT", 5 * time.Minute, 4},
		{"EARLY", 5*time.Minute + time.Nanosecond, 3},
	} {
		// All candidates fall inside the same slot, away from its endpoints.
		sample := target.Add(-tc.age)
		var data []model.Quote
		for _, at := range []time.Time{target.Add(-10 * time.Minute), sample.Add(-time.Second), sample, target.Add(time.Nanosecond), target.Add(10 * time.Minute), latest} {
			data = append(data, model.Quote{Market: "alpaca", Symbol: tc.symbol, Feed: model.BinanceStockMidpointFeed, Time: at, Bid: 99.5, Ask: 100.5, Price: 100})
		}
		if err := s.PutQuotes(ctx, data); err != nil {
			t.Fatal(err)
		}
		got, err := StockChart(ctx, path, tc.symbol, latest.Add(24*time.Hour))
		if err != nil || len(got) != tc.count || tc.count == 4 && !got[1].Time.Equal(sample) {
			t.Fatalf("%s: unexpected one-hour sample, got %+v, err %v", tc.symbol, got, err)
		}
	}
}

func TestStockChartNeverCreatesDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.db")
	if _, err := StockChart(context.Background(), path, "SPY", time.Now()); err == nil {
		t.Fatal("missing database reported as valid")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("chart must not create storage")
	}
}

func TestStockChartKeepsUTCSlotsAcrossGaps(t *testing.T) {
	path := filepath.Join(t.TempDir(), "slots.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	// These two occurrences of 01:15 fall in distinct UTC slots.
	early := time.Date(2026, 11, 1, 1, 15, 0, 0, time.FixedZone("EDT", -4*3600))
	late := time.Date(2026, 11, 1, 1, 15, 0, 0, time.FixedZone("EST", -5*3600))
	boundary := early.Truncate(30 * time.Minute).Add(30 * time.Minute)
	midnight := early.UTC().Truncate(24 * time.Hour)
	now := late.Add(2 * time.Minute)
	var quotes []model.Quote
	for i, at := range []time.Time{
		midnight.AddDate(0, 0, -12), midnight.Add(-time.Nanosecond), midnight,
		early, early.Add(time.Minute), boundary.Add(-time.Nanosecond),
		boundary, late, late.Add(time.Minute), now, now.Add(time.Nanosecond),
	} {
		price := 100 + float64(i)
		quotes = append(quotes, model.Quote{Market: "alpaca", Symbol: "ABC", Feed: model.BinanceStockMidpointFeed,
			Time: at, Price: price, Bid: price, Ask: price})
	}
	if err := s.PutQuotes(ctx, quotes); err != nil {
		t.Fatal(err)
	}
	// Reference sampling over all source rows, independent of the SQL day bounds.
	var want []model.Quote
	for i, q := range quotes {
		if q.Time.After(now) {
			continue
		}
		slot := q.Time.Truncate(30 * time.Minute)
		first := i == 0 || quotes[i-1].Time.Before(slot)
		last := q.Time.Equal(now) || !quotes[i+1].Time.Before(slot.Add(30*time.Minute))
		if first || last || q.Time.Equal(early.Add(time.Minute)) { // nearest to 01:17 EDT
			want = append(want, q)
		}
	}
	got, err := StockChart(ctx, path, "ABC", now)
	if err != nil || len(got) != len(want) {
		t.Fatalf("got %d samples, want %d, err %v", len(got), len(want), err)
	}
	for i, q := range got {
		if !q.Time.Equal(want[i].Time) || q.Price != want[i].Price {
			t.Fatalf("sample %d: got %v, want %v", i, q.Time, want[i].Time)
		}
	}
	if _, err := s.db.Exec("UPDATE quotes SET price=0 WHERE ts=?", midnight.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := StockChart(ctx, path, "ABC", now); !errors.Is(err, ErrInvalidData) {
		t.Fatal("invalid sampled price was accepted")
	}
}

// An on-disk chart includes opening the read-only snapshot, sampling it and closing it.
func BenchmarkStockChart(b *testing.B) {
	path := filepath.Join(b.TempDir(), "chart.db")
	s, err := Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 18, 23, 59, 0, 0, time.UTC)
	start := now.Add(-14*24*time.Hour + time.Minute)
	for _, tc := range []struct {
		symbol string
		keep   string
		count  int
	}{
		{"EMPTY", "0", 0},
		{"NEW", "i >= 14*1440-60", 4},
		{"SESSION", "i/1440%7 >= 2 AND i%1440 BETWEEN 870 AND 1259", 260},
		{"DENSE", "1", 1344},
	} {
		if _, err := s.db.ExecContext(ctx, `WITH RECURSIVE minutes(i) AS (
			SELECT 0 UNION ALL SELECT i+1 FROM minutes WHERE i<14*1440-1
		) INSERT INTO quotes(market,symbol,feed,ts,price)
			SELECT 'alpaca',?,?,?+i*?,100 FROM minutes WHERE `+tc.keep,
			tc.symbol, qualifiedStockSeries, start.UnixNano(), time.Minute.Nanoseconds()); err != nil {
			b.Fatal(err)
		}
		b.Run(tc.symbol, func(b *testing.B) {
			for b.Loop() {
				got, err := StockChart(ctx, path, tc.symbol, now)
				if err != nil || len(got) != tc.count {
					b.Fatalf("got %d points; want %d; err %v", len(got), tc.count, err)
				}
			}
		})
	}
}
