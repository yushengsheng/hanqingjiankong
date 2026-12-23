// Package diagnostics exposes only bounded, aggregate notification health.
package diagnostics

import (
	"context"
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"time"

	_ "modernc.org/sqlite"
)

type Snapshot struct {
	Version   string    `json:"version"`
	CheckedAt time.Time `json:"checked_at"`
	Telegram  Storage   `json:"telegram"`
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

var errInvalid = errors.New("invalid diagnostic state")

const maxSafeInteger int64 = 1<<53 - 1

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

func readOutbox(ctx context.Context, tx *sql.Tx, query string, statuses ...string) Storage {
	counts := make(map[string]int64, len(statuses))
	for _, status := range statuses {
		counts[status] = 0
	}
	rows, err := tx.QueryContext(ctx, query)
	if err != nil {
		return unavailable(err)
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var n int64
		if err = rows.Scan(&status, &n); err != nil {
			return unavailable(errInvalid)
		}
		if _, ok := counts[status]; !ok || n < 0 || n > maxSafeInteger {
			return unavailable(errInvalid)
		}
		counts[status] = n
	}
	if err := rows.Err(); err != nil {
		return unavailable(err)
	}
	attention := counts["failed"] > 0 || counts["unknown"] > 0
	return Storage{Available: true, Counts: counts, NeedsAttention: &attention}
}

func collect(ctx context.Context, source string, now time.Time) Snapshot {
	result := Snapshot{Version: "v0.8.11", CheckedAt: now.UTC()}
	err := readDB(ctx, source, func(tx *sql.Tx) error {
		result.Webhook = readOutbox(ctx, tx, "SELECT status,COUNT(*) FROM outbox GROUP BY status",
			"pending", "accepted", "failed", "expired", "cancelled")
		result.Telegram = readOutbox(ctx, tx, "SELECT status,COUNT(*) FROM telegram_outbox GROUP BY status",
			"pending", "retryable", "sending", "accepted", "failed", "unknown", "expired", "cancelled")
		return nil
	})
	if err != nil {
		result.Webhook, result.Telegram = unavailable(err), unavailable(err)
		return result
	}
	// Both queues share one database. Report its size only once, under Webhook.
	if result.Webhook.Available {
		result.Webhook.DatabaseBytes, result.Webhook.WALBytes, err = fileSizes(source)
		if err != nil {
			result.Webhook = unavailable(err)
		}
	}
	return result
}
