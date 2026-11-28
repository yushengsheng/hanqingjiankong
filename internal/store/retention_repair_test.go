package store

import (
	"context"
	"marketwatch/internal/model"
	"path/filepath"
	"testing"
	"time"
)

func TestRepairPrunePreservesNotificationCursorIdentity(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	old := time.Now().Add(-100 * 24 * time.Hour)
	if err := s.RecordEvent(ctx, model.Event{ID: "old", CreatedAt: old}, false); err != nil {
		t.Fatal(err)
	}
	// Keep the largest rowid as a cursor sentinel even when every event is old.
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
	if err := s.RecordEvent(ctx, model.Event{ID: "new", CreatedAt: time.Now()}, false); err != nil {
		t.Fatal(err)
	}
	var row int
	if err := s.db.QueryRow("SELECT rowid FROM events WHERE id='new'").Scan(&row); err != nil || row <= 1 {
		t.Fatalf("cursor rowid reused: %d %v", row, err)
	}
}
