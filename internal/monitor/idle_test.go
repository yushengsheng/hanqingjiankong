package monitor

import (
	"context"
	"marketwatch/internal/store"
	"path/filepath"
	"testing"
	"time"
)

func TestEmptyWatchlistsAreIdleWithoutWebhook(t *testing.T) {
	db, err := store.Open(filepath.Join(t.TempDir(), "idle.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	m, err := New(Options{Store: db, Rules: nil, Feeds: nil, DryRun: false, TTL: time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second})
	if err != nil {
		t.Fatalf("empty pools must support idle: %v", err)
	}
	results := m.Tick(context.Background(), time.Now().UTC())
	if len(results) != 0 {
		t.Fatal("idle pools emitted results")
	}
	if err = m.Deliver(context.Background(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
}
