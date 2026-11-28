package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"

	"marketwatch/internal/model"
	"modernc.org/sqlite"
)

var ErrInvalidData = errors.New("invalid or stale market data")

// Use a distinct storage series so legacy price-only midpoints never become
// alert anchors. Keep the public feed and rule/cooldown identities unchanged.
const qualifiedStockSeries = "binance-stock-midpoint:spread-1pct-v1"

type Store struct{ db *sql.DB }
type Job struct {
	Event    model.Event
	Attempts int
}

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("database path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{db: db}
	_, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL; PRAGMA busy_timeout=5000;
 CREATE TABLE IF NOT EXISTS quotes(market TEXT,symbol TEXT,feed TEXT,ts INTEGER,price REAL NOT NULL,PRIMARY KEY(market,symbol,feed,ts));
 CREATE TABLE IF NOT EXISTS rule_state(rule_key TEXT,direction TEXT,active INTEGER,last_event INTEGER,last_quote INTEGER,PRIMARY KEY(rule_key,direction));
 CREATE TABLE IF NOT EXISTS events(id TEXT PRIMARY KEY,payload TEXT NOT NULL,created INTEGER NOT NULL,dry_run INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS outbox(id TEXT PRIMARY KEY REFERENCES events(id),payload TEXT NOT NULL,status TEXT NOT NULL,attempts INTEGER NOT NULL DEFAULT 0,next_at INTEGER NOT NULL,expires INTEGER NOT NULL,last_error TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS notification_cancellations(event_id TEXT PRIMARY KEY,reason TEXT NOT NULL);
 CREATE INDEX IF NOT EXISTS events_created_idx ON events(created DESC);
 CREATE INDEX IF NOT EXISTS quotes_ts_idx ON quotes(ts);
 CREATE INDEX IF NOT EXISTS outbox_due_idx ON outbox(status,next_at,expires);`)
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}
func (s *Store) Close() error { return s.db.Close() }
func (s *Store) PutQuotes(ctx context.Context, quotes []model.Quote) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, q := range quotes {
		if !validPrice(q.Price) || q.Time.IsZero() || q.Market == "" || q.Symbol == "" || q.Feed == "" {
			return ErrInvalidData
		}
		series := q.Feed
		if series == qualifiedStockSeries {
			return ErrInvalidData
		}
		if q.Feed == model.BinanceStockMidpointFeed {
			if spread, ok := q.StockSpreadPercent(); !ok || model.StockSpreadExceedsLimit(spread) {
				return ErrInvalidData
			}
			series = qualifiedStockSeries
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO quotes(market,symbol,feed,ts,price) VALUES(?,?,?,?,?) ON CONFLICT(market,symbol,feed,ts) DO UPDATE SET price=excluded.price", q.Market, q.Symbol, series, q.Time.UnixNano(), q.Price); err != nil {
			return err
		}
	}
	return tx.Commit()
}
func (s *Store) Anchor(ctx context.Context, market, symbol, feed string, target time.Time, tolerance time.Duration) (model.Quote, error) {
	var q model.Quote
	var ts int64
	q.Market = market
	q.Symbol = symbol
	q.Feed = feed
	series := feed
	if feed == model.BinanceStockMidpointFeed {
		series = qualifiedStockSeries
	}
	err := s.db.QueryRowContext(ctx, "SELECT ts,price FROM quotes WHERE market=? AND symbol=? AND feed=? AND ts<=? AND ts>=? ORDER BY ts DESC LIMIT 1", market, symbol, series, target.UnixNano(), target.Add(-tolerance).UnixNano()).Scan(&ts, &q.Price)
	if err != nil {
		return q, err
	}
	q.Time = time.Unix(0, ts).UTC()
	return q, nil
}
func (s *Store) Prune(ctx context.Context, before time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM quotes WHERE ts<?", before.UnixNano()); err != nil {
		return err
	}
	cutoff := time.Now().Add(-90 * 24 * time.Hour).UnixNano()
	// Retain pending/unknown tasks and the maximum event rowid: the read-only IM
	// consumer uses rowid as a durable cursor, so recycling it would skip new alerts.
	if _, err = tx.ExecContext(ctx, "DELETE FROM outbox WHERE status IN ('accepted','failed','expired','cancelled') AND id IN (SELECT id FROM events WHERE created<?)", cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM notification_cancellations WHERE event_id IN (SELECT id FROM events WHERE created<? AND rowid<(SELECT COALESCE(MAX(rowid),0) FROM events) AND NOT EXISTS(SELECT 1 FROM outbox WHERE outbox.id=events.id))", cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM events WHERE created<? AND rowid<(SELECT COALESCE(MAX(rowid),0) FROM events) AND NOT EXISTS(SELECT 1 FROM outbox WHERE outbox.id=events.id)", cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM rule_state WHERE last_event<? AND last_quote<?", cutoff, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}
func validPrice(p float64) bool { return p > 0 && !math.IsNaN(p) && !math.IsInf(p, 0) }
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

// Evaluate commits direction state, event and outbox in one transaction.
func (s *Store) Evaluate(ctx context.Context, r model.Rule, q, a model.Quote, now time.Time, ttl time.Duration, dry bool) (*model.Event, error) {
	if !validPrice(q.Price) || !validPrice(a.Price) || q.Time.IsZero() || a.Time.IsZero() || r.Window <= 0 || r.Threshold <= 0 || math.IsNaN(r.Threshold) || math.IsInf(r.Threshold, 0) || r.ResetRatio <= 0 || r.ResetRatio >= 1 || r.Cooldown < 0 || r.AnchorTolerance < 0 || r.MaxPriceAge <= 0 || ttl <= 0 {
		return nil, ErrInvalidData
	}
	if r.Direction != "up" && r.Direction != "down" && r.Direction != "both" {
		return nil, ErrInvalidData
	}
	target := q.Time.Add(-r.Window)
	if q.Market != r.Market || q.Symbol != r.Symbol || a.Market != q.Market || a.Symbol != q.Symbol || a.Feed != q.Feed || q.Feed == "" || now.Sub(q.Time) > r.MaxPriceAge || q.Time.After(now.Add(5*time.Second)) || a.Time.After(target) || target.Sub(a.Time) > r.AnchorTolerance {
		return nil, ErrInvalidData
	}
	change := (q.Price/a.Price - 1) * 100
	if math.IsNaN(change) || math.IsInf(change, 0) {
		return nil, ErrInvalidData
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	directions := []string{r.Direction}
	if r.Direction == "both" {
		directions = []string{"up", "down"}
	}
	var result *model.Event
	key := ruleKey(r) + ":" + q.Feed
	for _, direction := range directions {
		var active int
		var last, lastQuote int64
		err = tx.QueryRowContext(ctx, "SELECT active,last_event,last_quote FROM rule_state WHERE rule_key=? AND direction=?", key, direction).Scan(&active, &last, &lastQuote)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if q.Time.UnixNano() <= lastQuote {
			continue
		}
		magnitude := change
		if direction == "down" {
			magnitude = -change
		}
		if active == 1 && magnitude < r.Threshold*r.ResetRatio {
			active = 0
		}
		due := last == 0 || now.UnixNano()-last >= r.Cooldown.Nanoseconds()
		if active == 0 && magnitude+1e-10 >= r.Threshold && due {
			id, e := eventID()
			if e != nil {
				return nil, e
			}
			event := model.Event{ID: id, RuleID: r.ID, WebhookID: r.WebhookID, Market: q.Market, Symbol: q.Symbol, Feed: q.Feed, Direction: direction, Window: r.Window.String(), Threshold: r.Threshold, Change: change, Price: q.Price, AnchorPrice: a.Price, AnchorTime: a.Time, QuoteTime: q.Time, CreatedAt: now, ExpiresAt: now.Add(ttl)}
			payload, e := json.Marshal(event)
			if e != nil {
				return nil, e
			}
			if _, e = tx.ExecContext(ctx, "INSERT INTO events(id,payload,created,dry_run) VALUES(?,?,?,?)", id, string(payload), now.UnixNano(), dry); e != nil {
				return nil, e
			}
			if !dry {
				if _, e = tx.ExecContext(ctx, "INSERT INTO outbox(id,payload,status,next_at,expires) VALUES(?,?,'pending',?,?)", id, string(payload), now.UnixNano(), event.ExpiresAt.UnixNano()); e != nil {
					return nil, e
				}
			}
			result = &event
			active = 1
			last = now.UnixNano()
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO rule_state(rule_key,direction,active,last_event,last_quote) VALUES(?,?,?,?,?) ON CONFLICT(rule_key,direction) DO UPDATE SET active=excluded.active,last_event=excluded.last_event,last_quote=excluded.last_quote", key, direction, active, last, q.Time.UnixNano())
		if err != nil {
			return nil, err
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return result, nil
}
func (s *Store) Due(ctx context.Context, now time.Time, limit int) ([]Job, error) {
	if limit < 1 || limit > 1000 {
		return nil, errors.New("invalid outbox limit")
	}
	if _, err := s.db.ExecContext(ctx, "UPDATE outbox SET status='expired',last_error='notification expired' WHERE status='pending' AND expires<=?", now.UnixNano()); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT payload,attempts FROM outbox WHERE status='pending' AND next_at<=? AND expires>? ORDER BY next_at LIMIT ?", now.UnixNano(), now.UnixNano(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		var j Job
		var payload string
		if err = rows.Scan(&payload, &j.Attempts); err != nil {
			return nil, err
		}
		if err = json.Unmarshal([]byte(payload), &j.Event); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// CancelPending fences stale notifications before a deliberate configuration change.
func (s *Store) CancelPending(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx, "UPDATE outbox SET status='cancelled',last_error='configuration changed' WHERE status='pending'")
	return err
}

// BeginAttempt persists the attempt BEFORE network I/O. A crash may suppress delivery
// under the default one-attempt policy, rather than silently repeat a telephone call.
func (s *Store) BeginAttempt(ctx context.Context, id string, now time.Time, maxAttempts int) (bool, error) {
	res, err := s.db.ExecContext(ctx, "UPDATE outbox SET attempts=attempts+1,next_at=? WHERE id=? AND status='pending' AND next_at<=? AND expires>? AND attempts<?", now.Add(30*time.Second).UnixNano(), id, now.UnixNano(), now.UnixNano(), maxAttempts)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
func (s *Store) FinishAttempt(ctx context.Context, id, status string, next time.Time, message string) error {
	switch status {
	case "pending", "accepted", "failed", "expired":
	default:
		return errors.New("invalid delivery status")
	}
	if len(message) > 240 {
		message = message[:240]
	}
	_, err := s.db.ExecContext(ctx, "UPDATE outbox SET status=?,next_at=?,last_error=? WHERE id=?", status, next.UnixNano(), message, id)
	return err
}

// SafeError bounds persisted errors; callers must never pass credentials or response bodies.
func SafeError(err error) string {
	if err == nil {
		return ""
	}
	v := strings.ReplaceAll(err.Error(), "\n", " ")
	if len(v) > 240 {
		v = v[:240]
	}
	return v
}
func (s *Store) Stats(ctx context.Context) (map[string]int, error) {
	out := map[string]int{}
	for _, table := range []string{"quotes", "events", "outbox"} {
		var n int
		query := fmt.Sprintf("SELECT count(*) FROM %s", table)
		if err := s.db.QueryRowContext(ctx, query).Scan(&n); err != nil {
			return nil, err
		}
		out[table] = n
	}
	return out, nil
}

// RecentEvents returns the most recent triggered events up to limit (newest first).
func (s *Store) RecentEvents(ctx context.Context, limit int) ([]model.Event, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, "SELECT e.payload, e.dry_run, COALESCE(o.status,'not_queued') FROM events e LEFT JOIN outbox o ON o.id=e.id ORDER BY e.created DESC, e.rowid DESC LIMIT ?", limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]model.Event, 0)
	for rows.Next() {
		var payload string
		var dryRun int
		var webhookStatus string
		if err := rows.Scan(&payload, &dryRun, &webhookStatus); err != nil {
			return nil, err
		}
		var e model.Event
		if err := json.Unmarshal([]byte(payload), &e); err != nil {
			continue
		}
		if dryRun != 0 {
			e.Test = true
		}
		e.WebhookStatus = webhookStatus
		list = append(list, e)
	}
	return list, rows.Err()
}

// EventsSince returns events created since the specified timestamp.
func (s *Store) EventsSince(ctx context.Context, since time.Time) ([]model.Event, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT payload, dry_run FROM events WHERE created >= ? ORDER BY created ASC", since.UnixNano())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := make([]model.Event, 0)
	for rows.Next() {
		var payload string
		var dryRun int
		if err := rows.Scan(&payload, &dryRun); err != nil {
			return nil, err
		}
		var e model.Event
		if err := json.Unmarshal([]byte(payload), &e); err != nil {
			continue
		}
		if dryRun != 0 {
			e.Test = true
		}
		list = append(list, e)
	}
	return list, rows.Err()
}

// RecordEvent stores an externally detected event (such as an extreme market move)
// into the events table. Extreme alerts use the independent chat consumer and do not
// enqueue to outbox, ensuring no external webhooks are triggered.
func (s *Store) RecordEvent(ctx context.Context, e model.Event, dry bool) error {
	return s.recordEvent(ctx, e, dry, nil)
}

// RecordEventWithCommitCheck inserts a live audit event but leaves it invisible
// until check authorizes and calls commit with a final source validator. The
// insert obtains the SQLite write lock before check holds source locks. The
// validator runs synchronously at SQLite's veto point, before durability I/O.
func (s *Store) RecordEventWithCommitCheck(ctx context.Context, e model.Event, check func(commit func(validate func(time.Time) error) error) error) error {
	if check == nil {
		return errors.New("SQLite commit requires a source validator")
	}
	return s.recordEvent(ctx, e, false, check)
}

func (s *Store) recordEvent(ctx context.Context, e model.Event, dry bool, check func(func(func(time.Time) error) error) error) error {
	if e.CreatedAt.IsZero() {
		e.CreatedAt = time.Now().UTC()
	}
	if e.ExpiresAt.IsZero() {
		e.ExpiresAt = e.CreatedAt.Add(5 * time.Minute)
	}
	e.WebhookStatus = ""
	payload, err := json.Marshal(e)
	if err != nil {
		return err
	}
	dryInt := 0
	if dry || e.Test {
		dryInt = 1
	}
	now := e.CreatedAt.UnixNano()
	const insert = "INSERT INTO events(id,payload,created,dry_run) VALUES(?,?,?,?)"
	if check == nil {
		_, err = s.db.ExecContext(ctx, insert, e.ID, string(payload), now, dryInt)
		return err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	deadline, bounded := ctx.Deadline()
	var rejected error
	var validate func(time.Time) error
	if err = conn.Raw(func(raw any) error {
		hooks, ok := raw.(sqlite.HookRegisterer)
		if !ok {
			return errors.New("SQLite commit guard unavailable")
		}
		// driver.Tx.Commit has no context. Check at SQLite's commit veto
		// point, after entering the driver while rollback is still possible.
		hooks.RegisterCommitHook(func() int32 {
			now := time.Now()
			rejected = ctx.Err()
			if rejected == nil && bounded && !now.Before(deadline) {
				rejected = context.DeadlineExceeded
			}
			if rejected == nil {
				if validate == nil {
					rejected = errors.New("SQLite commit requires a source validator")
				} else {
					rejected = validate(now)
				}
			}
			if rejected != nil {
				return 1
			}
			return 0
		})
		return nil
	}); err != nil {
		return err
	}
	defer func() {
		_ = conn.Raw(func(raw any) error {
			raw.(sqlite.HookRegisterer).RegisterCommitHook(nil)
			return nil
		})
	}()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, insert, e.ID, string(payload), now, dryInt); err != nil {
		return err
	}
	return check(func(finalCheck func(time.Time) error) error {
		if finalCheck == nil {
			return errors.New("SQLite commit requires a source validator")
		}
		validate = finalCheck
		err := tx.Commit()
		if rejected != nil {
			return rejected
		}
		return err
	})
}
