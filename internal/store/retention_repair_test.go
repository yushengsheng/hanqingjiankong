package store

import (
	"context"
	"marketwatch/internal/model"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneRemovesFinalExpiredEventAndTerminalOutbox(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	old := time.Now().Add(-100 * 24 * time.Hour)
	if err := insertAuditEvent(ctx, s, model.Event{ID: "old", CreatedAt: old}, false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec("INSERT INTO outbox(id,payload,status,next_at,expires) VALUES('old','{}','accepted',0,0)"); err != nil {
		t.Fatal(err)
	}
	if err := s.Prune(ctx, time.Now().Add(-32*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := s.db.QueryRow("SELECT count(*) FROM outbox WHERE id='old'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("terminal outbox not pruned: %d %v", n, err)
	}
	if err := s.db.QueryRow("SELECT count(*) FROM events WHERE id='old'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("expired event not pruned: %d %v", n, err)
	}
}
