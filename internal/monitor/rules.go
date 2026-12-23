package monitor

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"marketwatch/internal/model"
)

// Tick performs bounded polling and state transitions, never network notification.
func (m *Monitor) Tick(ctx context.Context, now time.Time) []Result {
	return m.tick(ctx, now, roundQuotes{})
}

func (m *Monitor) tick(ctx context.Context, now time.Time, cache roundQuotes) []Result {
	results := make([]Result, 0, len(m.opt.Rules))
	var last localReference
	for _, r := range m.opt.Rules {
		results = append(results, m.checkRule(ctx, now, r, cache, &last))
	}
	if m.lastPrune.IsZero() || now.Sub(m.lastPrune) >= time.Hour {
		if err := m.opt.Store.Prune(ctx, now.Add(-m.opt.HistoryRetention)); err != nil {
			m.opt.Logger.Error("历史清理失败")
		} else {
			m.lastPrune = now
		}
	}
	return results
}

func (m *Monitor) checkRule(ctx context.Context, now time.Time, r model.Rule, cache roundQuotes, last *localReference) Result {
	result := Result{
		Observation: Observation{Market: r.Market, Symbol: r.Symbol},
		RuleID:      r.ID, Window: r.Window.String(),
	}
	key := WatchSymbol{Market: r.Market, Symbol: r.Symbol}
	item := cache[key]
	if item == nil {
		q, err := m.latest(ctx, key)
		item = &sample{q: q, err: err, maxAge: min(r.MaxPriceAge, maxObservationAge)}
		cache[key] = item
	} else if r.MaxPriceAge < item.maxAge {
		item.maxAge = r.MaxPriceAge
	}
	if stockSample(item.q, item.err) && result.stockSuspended(item.q, item.err, time.Now().UTC()) {
		return result
	}
	if item.err != nil {
		result.Status = "unavailable"
		result.Detail = "market closed or provider request unavailable; check feed access and network"
		return result
	}
	checkedAt := checkedTime(now)
	q := item.q
	result.setQuote(q)
	if !valid(q, r, checkedAt) {
		result.Status = "stale"
		result.Detail = "invalid, future or stale current price"
		return result
	}
	if result.rejectWideSpread(q) {
		return result
	}
	if !item.persisted {
		if err := m.opt.Store.PutQuotes(ctx, []model.Quote{q}); err != nil {
			result.Status = "storage_error"
			result.Detail = "price storage failed"
			return result
		}
		item.persisted = true
	}
	a, ok := m.reference(ctx, r, item, last, &result)
	if !ok {
		return result
	}
	result.AnchorPrice = a.Price
	result.AnchorTime = a.Time
	result.Change = q.ChangePercent(a)
	evaluatedAt := checkedTime(checkedAt)
	event, err := m.opt.Store.Evaluate(ctx, r, q, a, evaluatedAt, m.opt.TTL, m.opt.DryRun)
	if err != nil {
		// A ratio of two finite prices can overflow. Omit the invalid change
		// so this rule cannot make the entire status response unencodable.
		if !finite(result.Change) {
			result.Change = 0
		}
		result.Status = "evaluation_error"
		result.Detail = "rule evaluation failed"
	} else if event != nil {
		result.Status = "triggered"
		result.EventID = event.ID
		m.opt.Logger.Warn("行情达到阈值", "event_id", event.ID, "rule", r.ID, "change_percent", event.Change, "dry_run", m.opt.DryRun)
	} else {
		result.Status = "observed"
	}
	return result
}

type localReference struct {
	item              *sample
	window, tolerance time.Duration
	quote             model.Quote
	err               error
}

// A missing local reference may be filled by a closed bar from the same
// feed. Stock midpoints can only accumulate local, spread-qualified history.
func (m *Monitor) reference(ctx context.Context, r model.Rule, item *sample, last *localReference, result *Result) (model.Quote, bool) {
	q := item.q
	target := q.Time.Add(-r.Window)
	// The sample fixes market, symbol, feed and timestamp. Keep only the last
	// lookup: another window may backfill a better anchor into local history.
	a, err := last.quote, last.err
	if last.item != item || last.window != r.Window || last.tolerance != r.AnchorTolerance || ctx.Err() != nil {
		a, err = m.opt.Store.Anchor(ctx, q.Market, q.Symbol, q.Feed, target, r.AnchorTolerance)
		last.item = nil
		if err == nil || (q.Feed == model.BinanceStockMidpointFeed && errors.Is(err, sql.ErrNoRows)) {
			*last = localReference{item, r.Window, r.AnchorTolerance, a, err}
		}
	}
	if err == nil {
		return a, true
	}
	if !errors.Is(err, sql.ErrNoRows) {
		result.Status = "storage_error"
		result.Detail = "reference lookup failed"
		return model.Quote{}, false
	}
	if q.Feed == model.BinanceStockMidpointFeed {
		result.Status = "warming_up"
		result.Detail = "accumulating stock midpoint history for " + result.Window
		return model.Quote{}, false
	}
	c, cancel := context.WithTimeout(ctx, m.opt.RequestTimeout)
	a, err = m.opt.Feeds[r.Market].Anchor(c, r.Symbol, target, r.AnchorTolerance)
	cancel()
	if err != nil {
		result.Status = "warming_up"
		result.Detail = "historical reference unavailable"
		return model.Quote{}, false
	}
	// Reject missing/forward references before polluting local historical storage.
	if a.Market != q.Market || a.Symbol != q.Symbol || a.Feed != q.Feed ||
		a.Price <= 0 || !finite(a.Price) ||
		a.Time.IsZero() || a.Time.After(target) || target.Sub(a.Time) > r.AnchorTolerance {
		result.Status = "invalid_reference"
		return model.Quote{}, false
	}
	if err = m.opt.Store.PutQuotes(ctx, []model.Quote{a}); err != nil {
		result.Status = "storage_error"
		result.Detail = "reference storage failed"
		return model.Quote{}, false
	}
	return a, true
}
