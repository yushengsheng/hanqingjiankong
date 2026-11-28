package store

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func TestSessionDeferredExpiredIMIsStillFencedOnConfigurationChange(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "deferred.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now()
	for _, id := range []string{"affected-history", "unrelated-history"} {
		if err := s.RecordEvent(ctx, model.Event{ID: id, RuleID: id, CreatedAt: now.Add(-72 * time.Hour), ExpiresAt: now.Add(-71 * time.Hour)}, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.FenceNotifications(ctx, func(e model.Event) bool { return e.ID == "affected-history" }); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM notification_cancellations WHERE event_id='affected-history'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("session-deferred historical IM escaped configuration cancellation: n=%d err=%v", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM notification_cancellations WHERE event_id='unrelated-history'").Scan(&n); err != nil || n != 0 {
		t.Fatal("unrelated notification was cancelled")
	}
}

// Regression coverage for terminal preservation (not a separate RED cycle).
func TestSessionDeferredFenceNeverRevivesWebhookTerminalStates(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "matrix.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	for _, state := range []string{"pending", "accepted", "unknown", "failed", "expired", "cancelled", "im-only", "dry-run"} {
		e := model.Event{ID: state, CreatedAt: time.Now().Add(-48 * time.Hour), ExpiresAt: time.Now().Add(-47 * time.Hour)}
		if err := s.RecordEvent(ctx, e, state == "dry-run"); err != nil {
			t.Fatal(err)
		}
		if state != "im-only" && state != "dry-run" {
			if _, err := s.db.Exec("INSERT INTO outbox(id,payload,status,next_at,expires) VALUES(?,'{}',?,0,0)", state, state); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.FenceNotifications(ctx, func(model.Event) bool { return true }); err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"pending", "accepted", "unknown", "failed", "expired", "cancelled", "im-only", "dry-run"} {
		t.Run(state, func(t *testing.T) {
			var n int
			if err := s.db.QueryRow("SELECT count(*) FROM notification_cancellations WHERE event_id=?", state).Scan(&n); err != nil {
				t.Fatal(err)
			}
			if (n == 1) != (state != "dry-run") {
				t.Fatalf("cancellation count=%d", n)
			}
			if state == "im-only" || state == "dry-run" {
				if err := s.db.QueryRow("SELECT count(*) FROM outbox WHERE id=?", state).Scan(&n); err != nil || n != 0 {
					t.Fatalf("created a webhook task: %d %v", n, err)
				}
				return
			}
			var actual string
			if err := s.db.QueryRow("SELECT status FROM outbox WHERE id=?", state).Scan(&actual); err != nil {
				t.Fatal(err)
			}
			want := state
			if state == "pending" {
				want = "cancelled"
			}
			if actual != want {
				t.Fatalf("state=%s want=%s", actual, want)
			}
		})
	}
}
