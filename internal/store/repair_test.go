package store

import (
	"context"
	"marketwatch/internal/model"
	"path/filepath"
	"testing"
	"time"
)

func TestRepairNotificationFenceIsSelectiveAndPersistent(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now()
	for _, id := range []string{"extreme-a", "normal-b"} {
		if err := s.RecordEvent(ctx, model.Event{ID: id, RuleID: id, CreatedAt: now}, false); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.FenceNotifications(ctx, func(e model.Event) bool { return e.ID == "extreme-a" }); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM notification_cancellations WHERE event_id='extreme-a'").Scan(&n); err != nil || n != 1 {
		t.Fatalf("fence not persistent: %d %v", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM notification_cancellations WHERE event_id='normal-b'").Scan(&n); err != nil || n != 0 {
		t.Fatal("ordinary wrongly cancelled")
	}
}
func TestRepairRecentHistoryIncludesWebhookOutcome(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now()
	if err := s.RecordEvent(ctx, model.Event{ID: "extreme", RuleID: "extreme-x", CreatedAt: now}, false); err != nil {
		t.Fatal(err)
	}
	recent, err := s.RecentEvents(ctx, 1)
	if err != nil || len(recent) != 1 {
		t.Fatal(err)
	}
	// History cannot label a trigger as a successful notification merely because it is live.
	if recent[0].WebhookStatus != "not_queued" {
		t.Fatalf("missing explicit no-webhook outcome: %q", recent[0].WebhookStatus)
	}
}
