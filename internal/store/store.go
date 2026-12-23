package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"marketwatch/internal/model"
	_ "modernc.org/sqlite"
)

var ErrInvalidData = errors.New("invalid or stale market data")
var ErrAmbiguousPath = errors.New("数据库路径含问号且问号前存在非空旧库，已停止打开，请先核对正式库和演练库")

// Only spread-qualified stock midpoints may serve as alert anchors.
const qualifiedStockSeries = model.BinanceStockMidpointFeed + ":spread-1pct-v1"

type Store struct {
	db                     *sql.DB
	put, anchor, saveState *sql.Stmt
	telegramRoute          string
}

// WithTelegram binds new evaluations to one generation's opaque destination.
// The original store retains ownership of the shared database connection.
func (s *Store) WithTelegram(route string) *Store {
	if s.telegramRoute == route {
		return s
	}
	bound := *s
	bound.telegramRoute = route
	return &bound
}

func databaseDSN(path string) (string, error) {
	if path == ":memory:" || strings.HasPrefix(path, "file:") {
		return path, nil
	}
	// Previous versions passed a bare filename to SQLite, discarding everything
	// from '?' onward, including a possible ".dry-run" suffix. Never switch
	// away from an existing database in that situation without review.
	if legacy, _, ok := strings.Cut(path, "?"); ok && legacy != "" {
		info, err := os.Stat(legacy)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", err
		}
		if err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return "", ErrAmbiguousPath
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	// Connection-local settings must survive driver reconnects.
	uri := url.URL{Scheme: "file", Path: abs, RawQuery: "_busy_timeout=5000&_synchronous=FULL"}
	return uri.String(), nil
}

func Open(path string) (*Store, error) {
	if path == "" {
		return nil, errors.New("database path is empty")
	}
	dsn, err := databaseDSN(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", dsn)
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
 CREATE TABLE IF NOT EXISTS telegram_outbox(id TEXT PRIMARY KEY REFERENCES events(id),route TEXT NOT NULL,status TEXT NOT NULL,attempts INTEGER NOT NULL DEFAULT 0,next_at INTEGER NOT NULL,expires INTEGER NOT NULL);
 CREATE TABLE IF NOT EXISTS telegram_throttle(route TEXT PRIMARY KEY,blocked_until INTEGER NOT NULL);
 CREATE INDEX IF NOT EXISTS outbox_expiry_idx ON outbox(status,expires) WHERE status='pending';
 CREATE INDEX IF NOT EXISTS telegram_due_idx ON telegram_outbox(route,next_at) WHERE status IN ('pending','retryable');
 CREATE INDEX IF NOT EXISTS telegram_expiry_idx ON telegram_outbox(expires) WHERE status IN ('pending','retryable');
 CREATE INDEX IF NOT EXISTS events_created_idx ON events(created DESC);
 CREATE INDEX IF NOT EXISTS quotes_ts_idx ON quotes(ts);
 CREATE INDEX IF NOT EXISTS outbox_due_idx ON outbox(status,next_at,expires);`)
	if err == nil {
		err = s.prepare()
	}
	if err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

// Only the per-sample queries live as long as the connection pool.
func (s *Store) prepare() error {
	var err error
	s.put, err = s.db.Prepare(`INSERT INTO quotes(market,symbol,feed,ts,price) VALUES(?,?,?,?,?)
		ON CONFLICT(market,symbol,feed,ts) DO UPDATE SET price=excluded.price`)
	if err != nil {
		return err
	}
	s.anchor, err = s.db.Prepare(`SELECT ts,price FROM quotes WHERE market=? AND symbol=? AND feed=?
		AND ts<=? AND ts>=? ORDER BY ts DESC LIMIT 1`)
	if err != nil {
		return err
	}
	s.saveState, err = s.db.Prepare(`INSERT INTO rule_state(rule_key,direction,active,last_event,last_quote) VALUES(?,?,?,?,?)
		ON CONFLICT(rule_key,direction) DO UPDATE SET active=excluded.active,last_event=excluded.last_event,last_quote=excluded.last_quote`)
	return err
}

func (s *Store) Close() error { return s.db.Close() }

func (s *Store) PutQuotes(ctx context.Context, quotes []model.Quote) error {
	// A single SQLite statement is already atomic; keep multi-quote imports together.
	if len(quotes) == 1 {
		return putQuote(ctx, s.put, quotes[0])
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt := tx.StmtContext(ctx, s.put)
	for _, q := range quotes {
		if err := putQuote(ctx, stmt, q); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func putQuote(ctx context.Context, stmt *sql.Stmt, q model.Quote) error {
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
	_, err := stmt.ExecContext(ctx, q.Market, q.Symbol, series, q.Time.UnixNano(), q.Price)
	return err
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
	err := s.anchor.QueryRowContext(ctx, market, symbol, series, target.UnixNano(), target.Add(-tolerance).UnixNano()).Scan(&ts, &q.Price)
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
	// Unary + keeps SQLite from scanning the entire status index for
	// completed jobs. Seek by the IDs of old events in both queues.
	const terminal = ` WHERE +status IN ('accepted','failed','expired','cancelled')
		AND id IN (SELECT id FROM events WHERE created<?)`
	if _, err = tx.ExecContext(ctx, "DELETE FROM outbox"+terminal, cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM telegram_outbox"+terminal, cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM telegram_throttle WHERE blocked_until<=?", time.Now().UnixNano()); err != nil {
		return err
	}
	const obsolete = `created<?
		AND NOT EXISTS(SELECT 1 FROM outbox WHERE outbox.id=events.id)
		AND NOT EXISTS(SELECT 1 FROM telegram_outbox WHERE telegram_outbox.id=events.id)`
	if _, err = tx.ExecContext(ctx, "DELETE FROM events WHERE "+obsolete, cutoff); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM rule_state WHERE last_event<? AND last_quote<?", cutoff, cutoff); err != nil {
		return err
	}
	return tx.Commit()
}
func validPrice(p float64) bool { return p > 0 && !math.IsNaN(p) && !math.IsInf(p, 0) }

func (s *Store) Stats(ctx context.Context) (map[string]int, error) {
	const query = `SELECT (SELECT count(*) FROM quotes), (SELECT count(*) FROM events), (SELECT count(*) FROM outbox)`
	var quotes, events, outbox int
	if err := s.db.QueryRowContext(ctx, query).Scan(&quotes, &events, &outbox); err != nil {
		return nil, err
	}
	return map[string]int{"quotes": quotes, "events": events, "outbox": outbox}, nil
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
	var payload sql.RawBytes
	var webhookStatus string
	var dryRun int
	var e model.Event
	for rows.Next() {
		if err := rows.Scan(&payload, &dryRun, &webhookStatus); err != nil {
			return nil, err
		}
		e = model.Event{}
		if err := json.Unmarshal(payload, &e); err != nil {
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
