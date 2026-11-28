// Package diagnostics exposes only bounded, aggregate notification health.
package diagnostics

import (
	"context"
	"database/sql"
	"errors"
	"math"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"time"
)

type Snapshot struct {
	Version   string    `json:"version"`
	CheckedAt time.Time `json:"checked_at"`
	Telegram  Telegram  `json:"telegram"`
	Webhook   Storage   `json:"webhook"`
}
type Storage struct {
	Available      bool             `json:"available"`
	Error          string           `json:"error,omitempty"`
	Counts         map[string]int64 `json:"counts,omitempty"`
	NeedsAttention *bool            `json:"needs_attention,omitempty"`
	DatabaseBytes  *int64           `json:"database_bytes,omitempty"`
	WALBytes       *int64           `json:"wal_bytes,omitempty"`
}
type Telegram struct {
	Storage
	UnresolvedCounts           map[string]int64 `json:"unresolved_counts,omitempty"`
	Cursor                     *int64           `json:"cursor,omitempty"`
	SourceMaxRowID             *int64           `json:"source_max_rowid,omitempty"`
	UnconsumedRows             *int64           `json:"unconsumed_rows,omitempty"`
	OldestPendingAgeSeconds    *float64         `json:"oldest_pending_age_seconds"`
	PendingAgeUnavailableCount *int64           `json:"pending_age_unavailable_count,omitempty"`
	LastPoll                   *time.Time       `json:"last_poll"`
	TargetPausedUntil          *time.Time       `json:"target_paused_until"`
	TargetPaused               *bool            `json:"target_paused,omitempty"`
}

var errInvalid = errors.New("invalid diagnostic state")

const maxSafeInteger int64 = 1<<53 - 1
const maxTimestamp = 253402300799.0 // Last UTC second encodable by JSON/RFC3339.

func unavailable(err error) Storage {
	category := "unavailable"
	if errors.Is(err, errInvalid) {
		category = "invalid_state"
	}
	return Storage{Error: category}
}

// readDB never creates a database, migrates a schema or checkpoints a WAL.
// query_only is defense in depth in addition to the SQLite URI mode=ro.
func readDB(ctx context.Context, path string, read func(*sql.Tx) error) error {
	if path == "" {
		return errors.New("missing storage")
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errInvalid
	}
	uri := url.URL{Scheme: "file", Path: abs}
	query := url.Values{"mode": {"ro"}, "_pragma": {"query_only(1)", "busy_timeout(0)"}}
	uri.RawQuery = query.Encode()
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = read(tx); err != nil {
		return err
	}
	return tx.Commit()
}
func fileSizes(path string) (*int64, *int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	size := info.Size()
	wal := int64(0)
	if info, err = os.Stat(path + "-wal"); err == nil {
		wal = info.Size()
	} else if !os.IsNotExist(err) {
		return nil, nil, err
	}
	if size < 0 || wal < 0 || size > maxSafeInteger || wal > maxSafeInteger {
		return nil, nil, errInvalid
	}
	return &size, &wal, nil
}
func counts(ctx context.Context, tx *sql.Tx, statuses []string) (map[string]int64, error) {
	result := make(map[string]int64, len(statuses))
	for _, s := range statuses {
		result[s] = 0
	}
	rows, err := tx.QueryContext(ctx, "SELECT status,COUNT(*) FROM outbox GROUP BY status")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int64
		if err = rows.Scan(&status, &n); err != nil {
			return nil, errInvalid
		}
		if _, ok := result[status]; !ok || n < 0 || n > maxSafeInteger {
			return nil, errInvalid
		}
		result[status] = n
	}
	return result, rows.Err()
}
func meta(ctx context.Context, tx *sql.Tx, key string) (string, bool, error) {
	var value string
	err := tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key=?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	if len(value) > 64 {
		return "", false, errInvalid
	}
	return value, true, nil
}
func integerMeta(ctx context.Context, tx *sql.Tx, key string) (int64, error) {
	value, ok, err := meta(ctx, tx, key)
	if err != nil || !ok {
		return 0, err
	}
	if value == "" {
		return 0, errInvalid
	}
	for _, c := range value {
		if c < '0' || c > '9' {
			return 0, errInvalid
		}
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n > maxSafeInteger {
		return 0, errInvalid
	}
	return n, nil
}
func timestampMeta(ctx context.Context, tx *sql.Tx, key string) (*time.Time, error) {
	value, ok, err := meta(ctx, tx, key)
	if err != nil || !ok {
		return nil, err
	}
	n, err := strconv.ParseFloat(value, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) || n < 0 || n > maxTimestamp {
		return nil, errInvalid
	}
	if n == 0 {
		return nil, nil
	}
	sec, frac := math.Modf(n)
	stamp := time.Unix(int64(sec), int64(frac*1e9)).UTC()
	return &stamp, nil
}
func pendingAge(ctx context.Context, tx *sql.Tx, now time.Time) (*float64, int64, error) {
	rows, err := tx.QueryContext(ctx, "PRAGMA table_info(outbox)")
	if err != nil {
		return nil, 0, err
	}
	hasCreated := false
	for rows.Next() {
		var cid, notnull, pk int
		var name, kind string
		var defaultValue any
		if err = rows.Scan(&cid, &name, &kind, &notnull, &defaultValue, &pk); err != nil {
			rows.Close()
			return nil, 0, err
		}
		if name == "created_at" {
			hasCreated = true
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, 0, err
	}
	const waiting = " FROM outbox WHERE status IN ('pending','retryable','waiting_session')"
	if !hasCreated {
		var n int64
		err = tx.QueryRowContext(ctx, "SELECT COUNT(*)"+waiting).Scan(&n)
		return nil, n, err
	}
	var total, missing, invalid int64
	var oldest sql.NullFloat64
	err = tx.QueryRowContext(ctx, `SELECT COUNT(*),COALESCE(SUM(CASE WHEN created_at IS NULL OR created_at<=0 THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN created_at IS NOT NULL AND (typeof(created_at) NOT IN ('integer','real') OR created_at<0 OR created_at>253402300799) THEN 1 ELSE 0 END),0),MIN(CASE WHEN typeof(created_at) IN ('integer','real') AND created_at>0 AND created_at<=253402300799 THEN created_at END)`+waiting).Scan(&total, &missing, &invalid, &oldest)
	if err != nil {
		return nil, 0, err
	}
	if invalid > 0 {
		return nil, 0, errInvalid
	}
	if total == 0 || missing > 0 {
		return nil, missing, nil
	}
	if !oldest.Valid || math.IsNaN(oldest.Float64) || math.IsInf(oldest.Float64, 0) {
		return nil, 0, errInvalid
	}
	age := math.Max(0, float64(now.Unix())+float64(now.Nanosecond())/1e9-oldest.Float64)
	return &age, missing, nil
}
func readTelegram(ctx context.Context, path string, now time.Time) Telegram {
	var result Telegram
	err := readDB(ctx, path, func(tx *sql.Tx) (err error) {
		result.Counts, err = counts(ctx, tx, []string{"pending", "retryable", "waiting_session", "sending", "unknown", "failed", "invalid", "expired", "accepted", "cancelled"})
		if err != nil {
			return err
		}
		if _, exists, err := meta(ctx, tx, "cursor"); err != nil {
			return err
		} else if !exists {
			return errInvalid
		}
		cursor, err := integerMeta(ctx, tx, "cursor")
		if err != nil {
			return err
		}
		result.Cursor = &cursor
		result.LastPoll, err = timestampMeta(ctx, tx, "last_poll")
		if err != nil {
			return err
		}
		result.TargetPausedUntil, err = timestampMeta(ctx, tx, "telegram.blocked_until")
		if err != nil {
			return err
		}
		paused := result.TargetPausedUntil != nil && result.TargetPausedUntil.After(now)
		result.TargetPaused = &paused
		failed, err := integerMeta(ctx, tx, "health.archived_failed")
		if err != nil {
			return err
		}
		invalid, err := integerMeta(ctx, tx, "health.archived_invalid")
		if err != nil {
			return err
		}
		if failed > maxSafeInteger-result.Counts["failed"] || invalid > maxSafeInteger-result.Counts["invalid"] {
			return errInvalid
		}
		result.UnresolvedCounts = map[string]int64{"unknown": result.Counts["unknown"], "failed": failed + result.Counts["failed"], "invalid": invalid + result.Counts["invalid"]}
		attention := result.UnresolvedCounts["unknown"] > 0 || result.UnresolvedCounts["failed"] > 0 || result.UnresolvedCounts["invalid"] > 0 || result.Counts["sending"] > 0
		result.NeedsAttention = &attention
		var missing int64
		result.OldestPendingAgeSeconds, missing, err = pendingAge(ctx, tx, now)
		result.PendingAgeUnavailableCount = &missing
		return err
	})
	if err == nil {
		result.DatabaseBytes, result.WALBytes, err = fileSizes(path)
	}
	if err != nil {
		return Telegram{Storage: unavailable(err)}
	}
	result.Available = true
	return result
}
func readSource(ctx context.Context, path string, cursor *int64) (Storage, *int64, *int64) {
	var result Storage
	var maximum int64
	var backlog *int64
	err := readDB(ctx, path, func(tx *sql.Tx) (err error) {
		result.Counts, err = counts(ctx, tx, []string{"pending", "accepted", "failed", "expired", "cancelled"})
		if err != nil {
			return err
		}
		if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(rowid),0) FROM events").Scan(&maximum); err != nil {
			return err
		}
		if maximum < 0 || maximum > maxSafeInteger {
			return errInvalid
		}
		if cursor != nil {
			var n int64
			if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM events WHERE rowid>?", *cursor).Scan(&n); err != nil {
				return err
			}
			backlog = &n
		}
		attention := result.Counts["failed"] > 0
		result.NeedsAttention = &attention
		return nil
	})
	if err == nil {
		result.DatabaseBytes, result.WALBytes, err = fileSizes(path)
	}
	if err != nil {
		return unavailable(err), nil, nil
	}
	result.Available = true
	return result, &maximum, backlog
}
func collect(ctx context.Context, source, telegram string, now time.Time) Snapshot {
	result := Snapshot{Version: "v0.8.11", CheckedAt: now.UTC(), Telegram: readTelegram(ctx, telegram, now)}
	result.Webhook, result.Telegram.SourceMaxRowID, result.Telegram.UnconsumedRows = readSource(ctx, source, result.Telegram.Cursor)
	return result
}
