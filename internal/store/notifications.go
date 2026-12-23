package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"marketwatch/internal/model"
)

// recordEvent shares Evaluate's transaction with direction state and both queues.
func (s *Store) recordEvent(ctx context.Context, tx *sql.Tx, event model.Event, dry bool) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	payload, now := string(raw), event.CreatedAt.UnixNano()
	_, err = tx.ExecContext(ctx, "INSERT INTO events(id,payload,created,dry_run) VALUES(?,?,?,?)",
		event.ID, payload, now, dry)
	if err != nil || dry {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO outbox(id,payload,status,next_at,expires) VALUES(?,?,'pending',?,?)",
		event.ID, payload, now, event.ExpiresAt.UnixNano())
	if err != nil || s.telegramRoute == "" {
		return err
	}
	_, err = tx.ExecContext(ctx, "INSERT INTO telegram_outbox(id,route,status,next_at,expires) VALUES(?,?,'pending',?,?)",
		event.ID, s.telegramRoute, now, event.TelegramDeadline().UnixNano())
	return err
}

// FenceNotifications cancels only snapshots invalidated by a deliberate change.
// Terminal deliveries and event history are left untouched.
func (s *Store) FenceNotifications(ctx context.Context, invalidate func(model.Event) bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id,payload FROM events WHERE dry_run=0 AND id IN (
		SELECT id FROM outbox WHERE status='pending'
		UNION SELECT id FROM telegram_outbox WHERE status IN ('pending','retryable')
	)`)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id, payload string
		if err = rows.Scan(&id, &payload); err != nil {
			rows.Close()
			return err
		}
		var e model.Event
		if err = json.Unmarshal([]byte(payload), &e); err != nil {
			rows.Close()
			return fmt.Errorf("invalid notification audit snapshot")
		}
		if invalidate(e) {
			ids = append(ids, id)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, err = tx.ExecContext(ctx, "UPDATE outbox SET status='cancelled',last_error='configuration changed' WHERE id=? AND status='pending'", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, cancelTelegram+" AND id=?", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
