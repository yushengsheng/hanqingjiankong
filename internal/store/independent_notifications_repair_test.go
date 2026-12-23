package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
)

// Seed historical rows directly. Production inserts ordinary events via Evaluate.
func insertAuditEvent(ctx context.Context, s *Store, event model.Event, dry bool) error {
	payload, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO events(id,payload,created,dry_run) VALUES(?,?,?,?)",
		event.ID, string(payload), event.CreatedAt.UnixNano(), dry || event.Test)
	return err
}

func TestFenceCancelsPendingChannelOnly(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "fence.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := t.Context()
	now := time.Now()
	cases := []struct {
		id, webhook, telegram, wantWebhook, wantTelegram string
	}{
		{"webhook-only", "pending", "accepted", "cancelled", "accepted"},
		{"telegram-only", "accepted", "retryable", "accepted", "cancelled"},
		{"both", "pending", "pending", "cancelled", "cancelled"},
		{"unchanged", "pending", "pending", "pending", "pending"},
		{"uncertain", "failed", "unknown", "failed", "unknown"},
		{"terminal", "expired", "accepted", "expired", "accepted"},
	}
	for _, tc := range cases {
		e := model.Event{ID: tc.id, CreatedAt: now.Add(-25 * time.Hour), ExpiresAt: now.Add(-time.Hour)}
		if err := insertAuditEvent(ctx, s, e, false); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("INSERT INTO outbox(id,payload,status,next_at,expires) VALUES(?,'{}',?,0,0)", tc.id, tc.webhook); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.Exec("INSERT INTO telegram_outbox(id,route,status,next_at,expires) VALUES(?,'desk',?,0,0)", tc.id, tc.telegram); err != nil {
			t.Fatal(err)
		}
	}
	checked := 0
	if err := s.FenceNotifications(ctx, func(e model.Event) bool {
		checked++
		return e.ID != "unchanged"
	}); err != nil {
		t.Fatal(err)
	}
	if checked != 4 {
		t.Fatalf("fence inspected %d snapshots, want exactly 4 with pending tasks", checked)
	}
	for _, tc := range cases {
		var status string
		if err := s.db.QueryRow("SELECT status FROM outbox WHERE id=?", tc.id).Scan(&status); err != nil || status != tc.wantWebhook {
			t.Fatalf("%s: webhook status=%s want=%s err=%v", tc.id, status, tc.wantWebhook, err)
		}
		checkTelegramStatus(t, s, tc.id, tc.wantTelegram)
	}
}

func TestPruneKeepsUnresolvedAndFreshEvents(t *testing.T) {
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
		{"fresh", "", now, true},
		{"old-audit", "", old, false},
	}
	for _, tc := range cases {
		e := model.Event{ID: tc.id, CreatedAt: tc.created}
		if err := insertAuditEvent(ctx, s, e, false); err != nil {
			t.Fatal(err)
		}
		if tc.status != "" {
			if _, err := s.db.Exec("INSERT INTO outbox(id,payload,status,next_at,expires) VALUES(?,'{}',?,0,0)", tc.id, tc.status); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.Prune(ctx, now.Add(-24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		var count int
		if err := s.db.QueryRow("SELECT count(*) FROM events WHERE id=?", tc.id).Scan(&count); err != nil {
			t.Fatal(err)
		}
		if (count == 1) != tc.retained {
			t.Errorf("%s: count=%d want retained=%v", tc.id, count, tc.retained)
		}
	}
}
