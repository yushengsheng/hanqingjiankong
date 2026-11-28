package store

import (
	"context"
	"encoding/json"
	"fmt"

	"marketwatch/internal/model"
)

// FenceNotifications cancels only snapshots invalidated by a deliberate change.
// Events remain as audit history. The IM sidecar reads the same cancellation IDs.
func (s *Store) FenceNotifications(ctx context.Context, invalidate func(model.Event) bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	// WeChat preparation-rejected events may wait beyond the original live TTL.
	// Fence retained live audit IDs regardless of expiry; accepted consumers do
	// not replay or rewrite their terminal status when a cancellation is added.
	rows, err := tx.QueryContext(ctx, "SELECT id,payload FROM events WHERE dry_run=0")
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
		if _, err = tx.ExecContext(ctx, "INSERT OR IGNORE INTO notification_cancellations(event_id,reason) VALUES(?,'configuration_changed')", id); err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, "UPDATE outbox SET status='cancelled',last_error='configuration changed' WHERE id=? AND status='pending'", id); err != nil {
			return err
		}
	}
	return tx.Commit()
}
