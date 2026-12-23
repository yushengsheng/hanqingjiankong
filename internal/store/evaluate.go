package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"math"
	"time"

	"marketwatch/internal/model"
)

func ruleKey(r model.Rule) string {
	b, _ := json.Marshal(r)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func eventID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

type directionState struct {
	direction       string
	active          int
	last, lastQuote int64
}

// Each rule has at most two directions. Load them in one indexed read,
// retaining a zero-valued state for any direction not yet evaluated.
func loadStates(ctx context.Context, tx *sql.Tx, key, direction string) ([]directionState, error) {
	var states []directionState
	if direction == "both" {
		states = []directionState{{direction: "up"}, {direction: "down"}}
	} else {
		states = []directionState{{direction: direction}}
	}
	// The key includes r.Direction. A single range seek fetches the one
	// or two rows without building a temporary IN list per evaluation.
	const query = `SELECT direction,active,last_event,last_quote FROM rule_state WHERE rule_key=?`
	rows, err := tx.QueryContext(ctx, query, key)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var state directionState
	for rows.Next() {
		if err := rows.Scan(&state.direction, &state.active, &state.last, &state.lastQuote); err != nil {
			return nil, err
		}
		for i := range states {
			if state.direction == states[i].direction {
				states[i] = state
			}
		}
	}
	return states, rows.Err()
}

// Evaluate commits direction state, event and outbox in one transaction.
func (s *Store) Evaluate(ctx context.Context, r model.Rule, q, a model.Quote, now time.Time, ttl time.Duration, dry bool) (*model.Event, error) {
	if !validPrice(q.Price) || !validPrice(a.Price) || q.Time.IsZero() || a.Time.IsZero() ||
		r.Window <= 0 || r.Threshold <= 0 || math.IsNaN(r.Threshold) || math.IsInf(r.Threshold, 0) ||
		!(r.ResetRatio > 0 && r.ResetRatio < 1) || r.Cooldown < 0 ||
		r.AnchorTolerance < 0 || r.MaxPriceAge <= 0 || ttl <= 0 {
		return nil, ErrInvalidData
	}
	if r.Direction != "up" && r.Direction != "down" && r.Direction != "both" {
		return nil, ErrInvalidData
	}
	target := q.Time.Add(-r.Window)
	if q.Market != r.Market || q.Symbol != r.Symbol || a.Market != q.Market || a.Symbol != q.Symbol ||
		a.Feed != q.Feed || q.Feed == "" || now.Sub(q.Time) > r.MaxPriceAge || q.Time.After(now.Add(5*time.Second)) ||
		a.Time.After(target) || target.Sub(a.Time) > r.AnchorTolerance {
		return nil, ErrInvalidData
	}
	change := q.ChangePercent(a)
	if math.IsNaN(change) || math.IsInf(change, 0) {
		return nil, ErrInvalidData
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var result *model.Event
	key := ruleKey(r) + ":" + q.Feed
	states, err := loadStates(ctx, tx, key, r.Direction)
	if err != nil {
		return nil, err
	}
	save := tx.StmtContext(ctx, s.saveState)
	for _, state := range states {
		if q.Time.UnixNano() <= state.lastQuote {
			continue
		}
		direction, active, last := state.direction, state.active, state.last
		magnitude := change
		if direction == "down" {
			magnitude = -change
		}
		if active == 1 && magnitude < r.Threshold*r.ResetRatio {
			active = 0
		}
		due := last == 0 || now.UnixNano()-last >= r.Cooldown.Nanoseconds()
		if active == 0 && model.ReachesThreshold(magnitude, r.Threshold) && due {
			id, e := eventID()
			if e != nil {
				return nil, e
			}
			event := model.Event{
				ID: id, RuleID: r.ID, WebhookID: r.WebhookID,
				Market: q.Market, Symbol: q.Symbol, Feed: q.Feed,
				Direction: direction, Window: r.Window.String(), Threshold: r.Threshold,
				Change: change, Price: q.Price, AnchorPrice: a.Price,
				AnchorTime: a.Time, QuoteTime: q.Time, CreatedAt: now, ExpiresAt: now.Add(ttl),
			}
			if err := s.recordEvent(ctx, tx, event, dry); err != nil {
				return nil, err
			}
			result = &event
			active = 1
			last = now.UnixNano()
		}
		_, err = save.ExecContext(ctx, key, direction, active, last, q.Time.UnixNano())
		if err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}
