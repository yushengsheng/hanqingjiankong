package store

import (
	"context"
	"marketwatch/internal/model"
	"path/filepath"
	"testing"
	"time"
)

func TestRepairRecentHistoryIncludesWebhookOutcome(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	now := time.Now()
	if err := insertAuditEvent(ctx, s, model.Event{ID: "retained", RuleID: "retained-rule", CreatedAt: now}, false); err != nil {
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
