package monitor

import (
	"context"
	"time"

	"marketwatch/internal/model"
)

const maxObservationAge = 2 * time.Minute

// A round belongs to one Poll. No price, error or successful write is reused
// across polling cycles, even when the symbol and timestamp are identical.
type roundQuotes map[WatchSymbol]*sample
type sample struct {
	q         model.Quote
	err       error
	persisted bool
	maxAge    time.Duration
}

// Poll evaluates rules first. Observation can reuse a validated, persisted REST
// trade while fresh for every matching rule. Streams are always sampled again.
func (m *Monitor) Poll(ctx context.Context, now time.Time) ([]Result, []Observation) {
	quotes := roundQuotes{}
	results := m.tick(ctx, now, quotes)
	return results, m.observe(ctx, now, quotes)
}

func (s *sample) usableForDisplay(now time.Time) bool {
	return s != nil && s.persisted && (s.q.Feed == model.BinanceSpotFeed || s.q.Feed == model.BinanceEquityPerpFeed) &&
		checkedTime(now).Sub(s.q.Time) <= s.maxAge
}

func (m *Monitor) latest(ctx context.Context, watch WatchSymbol) (model.Quote, error) {
	c, cancel := context.WithTimeout(ctx, m.opt.RequestTimeout)
	defer cancel()
	return m.opt.Feeds[watch.Market].Latest(c, watch.Symbol)
}

func checkedTime(floor time.Time) time.Time {
	if now := time.Now().UTC(); now.After(floor) {
		return now
	}
	return floor
}
