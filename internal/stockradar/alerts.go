package stockradar

import (
	"context"
	"crypto/rand"
	"errors"
	"math"
	"time"

	"marketwatch/internal/model"
)

const (
	maxCooldown      = 30 * 24 * time.Hour
	maxRestoredRules = 2 * maxSymbols * len(windows)
	maxOffers        = 32
)

func ruleID(symbol, period string) string { return "extreme-" + Market + "-" + symbol + "-" + period }

// IsAlert matches the scanner's complete cash-price alert identity. Legacy
// ordinary stock rules use the alpaca market, including on Binance midpoint data.
func IsAlert(e model.Event) bool {
	if e.Market != Market || e.Feed != Feed || e.WebhookID != "" || !symbolPattern.MatchString(e.Symbol) {
		return false
	}
	for _, w := range windows {
		if e.Window == w.duration.String() && e.RuleID == ruleID(e.Symbol, w.name) {
			return true
		}
	}
	return false
}

// RestoreCooldowns merges recent persisted live stock events before or after
// catalog discovery. It deliberately never calls the config callback: keep
// the maximum policy horizon so increasing cooldown can use restored history.
func (s *Scanner) RestoreCooldowns(events []model.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restoreCooldowns(events, time.Now())
}

// ReplaceCooldowns swaps database-owned state without touching the quote
// catalog, connection, or price history. An empty database clears the state.
func (s *Scanner) ReplaceCooldowns(events []model.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.cooldowns)
	s.cooldownOverflowUntil, s.nextPrune = time.Time{}, time.Time{}
	s.restoreCooldowns(events, time.Now())
}

func (s *Scanner) restoreCooldowns(events []model.Event, now time.Time) {
	s.pruneCooldowns(now)
	for _, e := range events {
		if e.ID == "" || e.Test || e.CreatedAt.IsZero() || e.CreatedAt.After(now) || now.Sub(e.CreatedAt) >= maxCooldown || !IsAlert(e) {
			continue
		}
		s.noteCooldown(e.RuleID, e.CreatedAt)
	}
}

// RememberRecordedAlert advances the scanner's early filter after a durable
// write. A DurableRecorder calls it before releasing its storage switch gate.
func (s *Scanner) RememberRecordedAlert(e model.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.noteCooldown(e.RuleID, e.CreatedAt)
}

func (s *Scanner) pruneCooldowns(now time.Time) {
	for id, ts := range s.cooldowns {
		if now.Sub(ts) >= maxCooldown {
			delete(s.cooldowns, id)
		}
	}
}

func (s *Scanner) noteCooldown(id string, when time.Time) {
	if previous, ok := s.cooldowns[id]; ok {
		if previous.Before(when) {
			s.cooldowns[id] = when
		}
	} else if len(s.cooldowns) < maxRestoredRules {
		s.cooldowns[id] = when
	} else if until := when.Add(maxCooldown); until.After(s.cooldownOverflowUntil) {
		// Missing cooldown evidence must not allow a duplicate notification.
		s.cooldownOverflowUntil = until
	}
}

type offer struct {
	entry      *entry
	epoch      uint64
	quote      point
	quoteAfter int64
	anchor     sample
	window     int
	event      model.Event
}

type offerContextKey struct{}

// DurableRecorder persists the event and updates the active cooldown cache
// in the same critical section as a storage switch.
type DurableRecorder func(context.Context, model.Event) error

func (f DurableRecorder) RecordEvent(ctx context.Context, e model.Event) error { return f(ctx, e) }

func (s *Scanner) alertsReady() bool {
	return s.recorder != nil
}

func (s *Scanner) evaluate(ctx context.Context, now time.Time) {
	if !s.alertsReady() || ctx.Err() != nil {
		return
	}
	cfg := s.config()
	if !cfg.Enabled || !cfg.NotifyWechat || cfg.Validate() != nil {
		return
	}
	thresholds := [len(windows)]float64{cfg.Threshold5m, cfg.Threshold1h, cfg.Threshold4h, cfg.Threshold24h}
	started := time.Now()
	for _, o := range s.alertOffers(now, cfg.Cooldown, thresholds) {
		if ctx.Err() == nil && s.offerCurrent(o, cfg.Cooldown, now.Add(time.Since(started))) {
			o.event.ID = rand.Text()
			recordCtx := ctx
			_, managed := s.recorder.(DurableRecorder)
			if managed {
				recordCtx = context.WithValue(ctx, offerContextKey{}, o)
			}
			if err := s.recorder.RecordEvent(recordCtx, o.event); err != nil {
				s.logger.Warn("Binance Stocks extreme event was not recorded", "symbol", o.event.Symbol, "window", o.event.Window)
			} else if !managed {
				s.RememberRecordedAlert(o.event)
			}
		}
	}
}

// The single Run loop is the only live evaluator; controller callbacks must
// execute outside s.mu even when they read scanner state or take eventGate.
func (s *Scanner) alertOffers(now time.Time, cooldown time.Duration, thresholds [len(windows)]float64) []offer {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.usableCatalog(now) || len(s.symbols) == 0 || now.Before(s.cooldownOverflowUntil) {
		return nil
	}
	if !now.Before(s.nextPrune) {
		s.pruneCooldowns(now)
		s.nextPrune = now.Add(time.Minute)
	}
	nowMS := now.UnixMilli()
	start := s.alertCursor % len(s.symbols)
	var offers []offer
	for j := 0; j < len(s.symbols); j++ {
		k := (start + j) % len(s.symbols)
		e := s.entries[s.symbols[k]]
		if s.state(e, nowMS) != "fresh" {
			continue
		}
		m := s.moves(e)
		for i, w := range windows {
			if !m[i].ok || math.Abs(m[i].change) < thresholds[i] {
				continue
			}
			id := ruleID(e.Symbol, w.name)
			if last := s.cooldowns[id]; !last.IsZero() && now.Sub(last) < cooldown {
				continue
			}
			direction := "up"
			if m[i].change < 0 {
				direction = "down"
			}
			event := model.Event{RuleID: id, Market: Market, Feed: Feed, Symbol: e.Symbol, Direction: direction, Window: w.duration.String(), Threshold: thresholds[i], Change: m[i].change, Price: e.quote.Price, AnchorPrice: m[i].anchor.price, AnchorTime: time.UnixMilli(m[i].anchor.millis()).UTC(), QuoteTime: time.UnixMilli(e.quote.Time).UTC(), CreatedAt: now.UTC(), ExpiresAt: now.Add(5 * time.Minute).UTC()}
			offers = append(offers, offer{entry: e, epoch: e.epoch, quote: e.quote, quoteAfter: e.quoteAfter, anchor: m[i].anchor, window: i, event: event})
		}
		if len(offers) >= maxOffers {
			s.alertCursor = k + 1
			break
		}
	}
	return offers
}

func (s *Scanner) offerCurrent(o offer, cooldown time.Duration, now time.Time) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.offerCurrentLocked(o, cooldown, now)
}

func (s *Scanner) offerCurrentLocked(o offer, cooldown time.Duration, now time.Time) bool {
	e := s.entries[o.event.Symbol]
	if !s.usableCatalog(now) || now.Before(s.cooldownOverflowUntil) || e != o.entry || e.epoch != o.epoch || e.quoteAfter != o.quoteAfter || e.quote != o.quote || s.state(e, now.UnixMilli()) != "fresh" {
		return false
	}
	m := s.moves(e)[o.window]
	if !m.ok || m.anchor != o.anchor || m.change != o.event.Change {
		return false
	}
	last := s.cooldowns[o.event.RuleID]
	return last.IsZero() || now.Sub(last) >= cooldown
}

// CommitAlert checks the exact scanner offer after the caller has acquired its
// controller gate AND SQLite write lock. Only the final commit runs under the
// scanner read lock, so the socket can ingest invalidations during both waits.
// commit must run the supplied validation synchronously at SQLite's veto
// point, without reacquiring scanner or controller locks.
func (s *Scanner) CommitAlert(ctx context.Context, e model.Event, cooldown time.Duration, commit func(validate func(time.Time) error) error) error {
	o, ok := ctx.Value(offerContextKey{}).(offer)
	if !ok || o.event != e {
		return errors.New("stock notification has no matching source offer")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	validate := func(now time.Time) error {
		if !s.offerCurrentLocked(o, cooldown, now) {
			return errors.New("stock notification source offer changed or expired")
		}
		return nil
	}
	if err := validate(time.Now()); err != nil {
		return err
	}
	return commit(validate)
}
