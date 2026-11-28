package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func TestIndependentFenceCoversPendingAndRetainedIMIncludingExpired(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "fence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now()
	cases := []struct {
		id                             string
		expiry                         time.Time
		pending, invalidate, cancelled bool
	}{
		{"old-pending", now.Add(23 * time.Hour), true, true, true},
		{"old-expired-pending", now.Add(-time.Hour), true, true, true},
		{"old-unexpired-im", now.Add(time.Hour), false, true, true},
		{"old-expired-im", now.Add(-time.Hour), false, true, true},
		{"ordinary-pending", now.Add(time.Hour), true, false, false},
		{"ordinary-im", now.Add(time.Hour), false, false, false},
	}
	for _, tc := range cases {
		e := model.Event{ID: tc.id, RuleID: tc.id, CreatedAt: now.Add(-25 * time.Hour), ExpiresAt: tc.expiry}
		if err := s.RecordEvent(ctx, e, false); err != nil {
			t.Fatal(err)
		}
		if tc.pending {
			payload, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := s.db.Exec("INSERT INTO outbox(id,payload,status,next_at,expires) VALUES(?,?,'pending',?,?)", e.ID, string(payload), e.CreatedAt.UnixNano(), e.ExpiresAt.UnixNano()); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.FenceNotifications(ctx, func(e model.Event) bool {
		for _, tc := range cases {
			if tc.id == e.ID {
				return tc.invalidate
			}
		}
		return false
	}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			var count int
			if err := s.db.QueryRow("SELECT count(*) FROM notification_cancellations WHERE event_id=?", tc.id).Scan(&count); err != nil {
				t.Fatal(err)
			}
			if (count == 1) != tc.cancelled {
				t.Errorf("cancellation=%d want=%v", count, tc.cancelled)
			}
			if tc.pending {
				var status string
				if err := s.db.QueryRow("SELECT status FROM outbox WHERE id=?", tc.id).Scan(&status); err != nil {
					t.Fatal(err)
				}
				want := "pending"
				if tc.cancelled {
					want = "cancelled"
				}
				if status != want {
					t.Errorf("status=%q want=%q", status, want)
				}
			}
		})
	}
}

func TestIndependentPruneKeepsCancellationsForRetainedEvents(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "prune.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now()
	old := now.Add(-100 * 24 * time.Hour)
	cases := []struct {
		id, status string
		created    time.Time
		retained   bool
	}{
		{"pending", "pending", old, true},
		{"unknown", "unknown", old, true},
		{"accepted", "accepted", old, false},
		{"failed", "failed", old, false},
		{"expired", "expired", old, false},
		{"cancelled", "cancelled", old, false},
		{"im", "", old, false},
		{"fresh", "", now, true},
		{"sentinel", "", old, true},
	}
	for _, tc := range cases {
		e := model.Event{ID: tc.id, CreatedAt: tc.created}
		if err := s.RecordEvent(ctx, e, false); err != nil {
			t.Fatal(err)
		}
		if tc.status != "" {
			if _, err := s.db.Exec("INSERT INTO outbox(id,payload,status,next_at,expires) VALUES(?,'{}',?,0,0)", tc.id, tc.status); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.db.Exec("INSERT INTO notification_cancellations(event_id,reason) VALUES(?,'configuration_changed')", tc.id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec("INSERT INTO notification_cancellations(event_id,reason) VALUES('orphan','configuration_changed')"); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(ctx, now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			for _, query := range []string{
				"SELECT count(*) FROM events WHERE id=?",
				"SELECT count(*) FROM notification_cancellations WHERE event_id=?",
			} {
				var count int
				if err := s.db.QueryRow(query, tc.id).Scan(&count); err != nil {
					t.Fatal(err)
				}
				if (count == 1) != tc.retained {
					t.Errorf("%s: count=%d want retained=%v", query, count, tc.retained)
				}
			}
		})
	}
	var orphan int
	if err := s.db.QueryRow("SELECT count(*) FROM notification_cancellations WHERE event_id='orphan'").Scan(&orphan); err != nil || orphan != 1 {
		t.Fatalf("orphan cancellation lost: %d %v", orphan, err)
	}
}
