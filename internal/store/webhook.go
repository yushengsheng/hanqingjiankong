package store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"marketwatch/internal/model"
)

type Job struct {
	Event    model.Event
	Attempts int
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
