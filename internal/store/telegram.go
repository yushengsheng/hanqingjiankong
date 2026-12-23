package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"math"
	"time"

	"marketwatch/internal/model"
)

const cancelTelegram = `UPDATE telegram_outbox SET status='cancelled' WHERE status IN ('pending','retryable')`

// ResetTelegram runs with the sender quiesced. A crash after claiming a message
// may have left an accepted request without a local acknowledgment.
func (s *Store) ResetTelegram(ctx context.Context, route string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE telegram_outbox
		SET status=CASE status WHEN 'sending' THEN 'unknown' ELSE 'cancelled' END
		WHERE status='sending' OR (status IN ('pending','retryable') AND route<>?)`, route)
	return err
}

// DeliverTelegram claims at most one notification for the single active
// sender. Never hold the database connection during the HTTP request.
func (s *Store) DeliverTelegram(ctx context.Context, route string, now time.Time, send func(context.Context, model.Event) model.TelegramResult) error {
	if route == "" {
		return nil
	}
	start := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, `UPDATE telegram_outbox SET status='expired'
		WHERE status IN ('pending','retryable') AND expires<=?`, now.UnixNano()); err != nil {
		return err
	}
	var id, payload string
	var attempts int
	err = tx.QueryRowContext(ctx, `SELECT t.id, e.payload, t.attempts FROM telegram_outbox t
		JOIN events e ON e.id=t.id
		WHERE t.route=? AND t.status IN ('pending','retryable') AND t.next_at<=? AND e.dry_run=0
		AND NOT EXISTS (SELECT 1 FROM telegram_throttle WHERE route=? AND blocked_until>?)
		ORDER BY t.next_at, t.rowid LIMIT 1`, route, now.UnixNano(), route, now.UnixNano()).Scan(&id, &payload, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "UPDATE telegram_outbox SET status='sending', attempts=attempts+1 WHERE id=?", id); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}

	var event model.Event
	result := model.TelegramResult{Status: "failed"}
	if json.Unmarshal([]byte(payload), &event) == nil && id == event.ID && !event.Test {
		switch {
		case !event.TelegramDeadline().After(now.Add(time.Since(start))):
			result.Status = "expired"
		case ctx.Err() != nil:
			result.Status = "retryable"
		default:
			result = send(ctx, event)
		}
	}
	// A concurrent shutdown must not discard a received acknowledgment or
	// rate limit. Bound this final local write independently of the request.
	finish, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.finishTelegram(finish, id, route, now.Add(time.Since(start)), attempts, result)
}

func (s *Store) finishTelegram(ctx context.Context, id, route string, now time.Time, attempts int, result model.TelegramResult) error {
	status := result.Status
	next := now.UnixNano()
	switch status {
	case "accepted", "failed", "unknown", "expired":
	case "retryable", "rate_limited":
		status = "retryable"
		backoff := min(15*time.Second<<min(attempts, 5), 5*time.Minute)
		delay := max(result.RetryAfter, backoff)
		if next > math.MaxInt64-int64(delay) {
			next = math.MaxInt64
		} else {
			next += int64(delay)
		}
	default:
		status = "unknown"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if result.Status == "rate_limited" {
		if _, err = tx.ExecContext(ctx, `INSERT INTO telegram_throttle(route,blocked_until) VALUES(?,?)
			ON CONFLICT(route) DO UPDATE SET blocked_until=max(blocked_until,excluded.blocked_until)`, route, next); err != nil {
			return err
		}
	}
	if _, err = tx.ExecContext(ctx, "UPDATE telegram_outbox SET status=?, next_at=? WHERE id=? AND status='sending'", status, next, id); err != nil {
		return err
	}
	return tx.Commit()
}
