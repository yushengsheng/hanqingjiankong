package equation

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func reviewService(t *testing.T) *Service {
	t.Helper()
	s, err := New(filepath.Join(t.TempDir(), "review.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	clock := time.Now().UTC()
	s.now = func() time.Time { return clock }
	s.wait = func(ctx context.Context, d time.Duration) error { clock = clock.Add(d); return ctx.Err() }
	return s
}
func reviewFetchAll(t *testing.T, s *Service) {
	t.Helper()
	for _, c := range channels {
		if err := s.fetchPage(context.Background(), c.key, false); err != nil {
			t.Fatal(err)
		}
	}
}
func reviewSnapshot(t *testing.T, s *Service) Snapshot {
	t.Helper()
	snap, err := s.Snapshot(context.Background(), "all", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	return snap
}
func TestReviewHealthWriteFailureRecoveryAndFreshness(t *testing.T) {
	s := reviewService(t)
	s.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return response(200, `{"items":[]}`), nil })}
	reviewFetchAll(t, s)
	if got := reviewSnapshot(t, s); got.Status.State != "ok" {
		t.Fatalf("fresh committed collection not healthy: %+v", got.Status)
	}
	if _, err := s.db.Exec(`PRAGMA query_only=ON`); err != nil {
		t.Fatal(err)
	}
	for _, c := range channels {
		if err := s.fetchPage(context.Background(), c.key, false); err == nil {
			t.Fatal("write failure not injected")
		}
	}
	snap := reviewSnapshot(t, s)
	if snap.Status.State == "ok" {
		t.Error("readable store with failed commits is falsely healthy")
	}
	for _, c := range snap.Status.Channels {
		if c.Error == "" {
			t.Errorf("write failure missing independent memory error for %s", c.Key)
		}
	}
	if _, err := s.db.Exec(`PRAGMA query_only=OFF`); err != nil {
		t.Fatal(err)
	}
	reviewFetchAll(t, s)
	if got := reviewSnapshot(t, s); got.Status.State != "ok" {
		t.Fatalf("successful durable retry did not recover: %+v", got.Status)
	}
	for _, c := range reviewSnapshot(t, s).Status.Channels {
		if c.Error != "" {
			t.Fatalf("recovered error not cleared: %+v", c)
		}
	}
	later := s.now().Add(2 * time.Minute)
	s.now = func() time.Time { return later }
	if got := reviewSnapshot(t, s); got.Status.State == "ok" {
		t.Error("stale in-process successes remain healthy")
	}
}
func TestReviewHealthRestartAndFatalWorkerExit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restart.db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range channels {
		if err = s.commitPage(context.Background(), c.key, page{}, false, "tag", time.Now().Add(-48*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if snap := reviewSnapshot(t, s); snap.Status.State == "ok" {
		t.Error("historical successes inherited as current generation health")
	}
	clock := time.Now()
	s.now = func() time.Time { return clock }
	s.wait = func(ctx context.Context, d time.Duration) error { clock = clock.Add(d); return ctx.Err() }
	s.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return response(304, ``), nil })}
	reviewFetchAll(t, s)
	if snap := reviewSnapshot(t, s); snap.Status.State != "ok" {
		t.Fatalf("fresh baseline not healthy: %+v", snap.Status)
	}
	if _, err = s.db.Exec(`ALTER TABLE events RENAME COLUMN detail_due TO injected_missing_detail_due`); err != nil {
		t.Fatal(err)
	}
	if err = s.Run(context.Background()); err == nil || errors.Is(err, context.Canceled) {
		t.Fatalf("fatal exit not injected: %v", err)
	}
	if snap := reviewSnapshot(t, s); snap.Status.State == "ok" {
		t.Error("fatal worker exit retained healthy snapshot")
	}
}
