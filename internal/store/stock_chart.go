package store

import (
	"context"
	"database/sql"
	"net/url"
	"path/filepath"
	"time"

	"marketwatch/internal/model"
)

// StockChart samples the first and last qualified midpoint in each UTC half
// hour over 14 calendar days, including today. It also includes the closest
// sample at or up to five minutes before the latest quote minus one hour.
// A separate reader leaves the monitor's write connection free.
func StockChart(ctx context.Context, path, symbol string, now time.Time) ([]model.Quote, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	uri := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_pragma=query_only(1)"}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return nil, err
	}
	defer db.Close()

	// Seek the first and last tick of each UTC day before expanding half-hour
	// slots. Skip empty days and closed hours without assuming trading times.
	// Keep ticks inline for index seeks and deduplicate overlapping hits by rowid.
	const query = `WITH RECURSIVE ticks AS NOT MATERIALIZED (
		SELECT rowid AS id, ts FROM quotes WHERE market='alpaca' AND symbol=?4 AND feed=?5
	), days(lo, hi) AS (
		SELECT ?1, min(?1+?8-1, ?3)
		UNION ALL
		SELECT hi+1, min(hi+?8, ?3) FROM days WHERE hi < ?3
	), bounds(start, first_ts, last_ts) AS MATERIALIZED (
		SELECT lo, (SELECT min(ts) FROM ticks WHERE ts BETWEEN lo AND hi),
		       (SELECT max(ts) FROM ticks WHERE ts BETWEEN lo AND hi)
		FROM days
	), offsets(offset) AS (
		SELECT 0
		UNION ALL
		SELECT offset+?2 FROM offsets WHERE offset+?2 < ?8
	), slots(lo, hi) AS MATERIALIZED (
		SELECT start+offset, min(?3, start+offset+?2-1)
		FROM bounds CROSS JOIN offsets
		WHERE first_ts IS NOT NULL AND start+offset <= last_ts AND start+offset+?2 > first_ts
	), reference(target) AS (
		SELECT max(last_ts)-?6 FROM bounds
	)
	SELECT ts, price FROM quotes WHERE rowid IN (
		SELECT (SELECT id FROM ticks WHERE ts BETWEEN lo AND hi ORDER BY ts LIMIT 1) FROM slots
		UNION ALL
		SELECT (SELECT id FROM ticks WHERE ts BETWEEN lo AND hi ORDER BY ts DESC LIMIT 1) FROM slots
		UNION ALL
		SELECT (SELECT id FROM ticks WHERE ts BETWEEN max(?1,target-?7) AND target ORDER BY ts DESC LIMIT 1) FROM reference
	) ORDER BY ts`
	const day = 24 * time.Hour
	start := now.UTC().Truncate(day).AddDate(0, 0, -13)
	rows, err := db.QueryContext(ctx, query, start.UnixNano(), (30 * time.Minute).Nanoseconds(),
		now.UnixNano(), symbol, qualifiedStockSeries, time.Hour.Nanoseconds(), (5 * time.Minute).Nanoseconds(), day.Nanoseconds())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	// Grow only the two-column result, then allocate the larger quotes once.
	type sample struct {
		ts    int64
		price float64
	}
	var samples []sample
	var q sample
	for rows.Next() {
		if err := rows.Scan(&q.ts, &q.price); err != nil {
			return nil, err
		}
		if !validPrice(q.price) {
			return nil, ErrInvalidData
		}
		samples = append(samples, q)
	}
	points := make([]model.Quote, len(samples))
	for i, q := range samples {
		points[i] = model.Quote{
			Market: "alpaca", Symbol: symbol, Feed: model.BinanceStockMidpointFeed,
			Time: time.Unix(0, q.ts).UTC(), Price: q.price,
		}
	}
	return points, rows.Err()
}
