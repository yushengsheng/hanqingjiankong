package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func TestEvaluateSnapshotsWebhookAndRestoresOutboxTarget(t *testing.T) {
	path := filepath.Join(t.TempDir(), "routing.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	r := model.Rule{ID: "one", WebhookID: "desk-a", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "up", ResetRatio: .8, Cooldown: time.Hour, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}
	q := model.Quote{Market: r.Market, Symbol: r.Symbol, Feed: "spot", Price: 110, Time: now}
	a := q
	a.Price = 100
	a.Time = now.Add(-time.Hour)
	event, err := s.Evaluate(ctx, r, q, a, now, 5*time.Minute, false)
	if err != nil || event == nil {
		s.Close()
		t.Fatalf("missing event %v", err)
	}
	if event.WebhookID != "desk-a" {
		s.Close()
		t.Fatalf("event lost original target: %+v", event)
	}
	r.WebhookID = "desk-b"
	event.WebhookID = "mutated-return"
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	jobs, err := s.Due(ctx, now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.WebhookID != "desk-a" {
		t.Fatalf("outbox did not retain original destination: %+v %v", jobs, err)
	}
	var payload string
	if err := s.db.QueryRowContext(ctx, "SELECT payload FROM events WHERE id=?", event.ID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(payload, `"webhook_id":"desk-a"`) {
		t.Fatal("persisted audit event lost target")
	}
	recent, err := s.RecentEvents(ctx, 10)
	if err != nil || len(recent) != 1 || recent[0].ID != event.ID || recent[0].WebhookID != "desk-a" {
		t.Fatalf("RecentEvents mismatch: %+v %v", recent, err)
	}
	second, err := s.Evaluate(ctx, r, q, a, now, 5*time.Minute, false)
	if err != nil || second == nil || second.WebhookID != "desk-b" {
		t.Fatalf("retarget inherited old arm/cooldown state: %+v %v", second, err)
	}
}

func TestDestinationParticipatesInRuleState(t *testing.T) {
	r := model.Rule{ID: "btc", WebhookID: "desk-a"}
	before := ruleKey(r)
	r.WebhookID = "desk-b"
	if before == ruleKey(r) {
		t.Fatal("target does not participate in state hash")
	}
}
