package equation

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestReviewRepairBudgetPersistsAndBoundsVisited(t *testing.T) {
	path := filepath.Join(t.TempDir(), "budget.db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(1000)}, NextCursor: "start"}, false)
	for i := 0; i < maxRepairPages; i++ {
		raw, _ := json.Marshal(i)
		err = s.commitPage(context.Background(), "pricechange", page{Items: []wireEvent{testEvent(999 - int64(i))}, NextCursor: string(raw)}, true, "", s.now())
		if err != nil {
			break
		}
	}
	if err == nil {
		t.Fatal("repair budget not exhausted")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var visited []byte
	var blocked string
	if err = s.db.QueryRow(`SELECT visited,error FROM repair_state WHERE channel='pricechange'`).Scan(&visited, &blocked); err != nil {
		t.Fatal(err)
	}
	var cursors []string
	if err = json.Unmarshal(visited, &cursors); err != nil {
		t.Fatal(err)
	}
	if len(cursors) > maxRepairPages || blocked == "" {
		t.Fatalf("unbounded or forgotten guard: cursors=%d error=%q", len(cursors), blocked)
	}
	calls := 0
	s.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return response(200, `{"items":[]}`), nil })}
	if err = s.fetchPage(context.Background(), "pricechange", true); err != nil {
		t.Fatal(err)
	}
	if calls != 0 {
		t.Fatal("exhausted repair restarted network loop")
	}
	if cp, target, _ := checkpoint(t, s); cp != 100 || target != 1000 {
		t.Fatal("budget exhaustion falsely advanced checkpoint")
	}
}

func TestReviewLegacyGapMigrationRetainsContinuationAndLostFloor(t *testing.T) {
	for _, lost := range []bool{true, false} {
		t.Run(map[bool]string{true: "lost", false: "active"}[lost], func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "legacy.db")
			s, err := New(path)
			if err != nil {
				t.Fatal(err)
			}
			mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
			mustPage(t, s, page{Items: []wireEvent{testEvent(110)}, NextCursor: "legacy"}, false)
			if lost {
				mustPage(t, s, page{Items: []wireEvent{testEvent(108)}}, true)
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			// The original schema had neither table; do not mutate archived evidence.
			if _, err = db.Exec(`DROP TABLE repair_state; DROP TABLE raw_details`); err != nil {
				t.Fatal(err)
			}
			if err = db.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = New(path)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if lost {
				mustPage(t, s, page{Items: []wireEvent{testEvent(200)}, NextCursor: "new"}, false)
				mustPage(t, s, page{Items: []wireEvent{testEvent(199), testEvent(110)}}, true)
			} else {
				mustPage(t, s, page{Items: []wireEvent{testEvent(109), testEvent(100)}}, true)
			}
			cp, _, cursor := checkpoint(t, s)
			want := int64(110)
			if lost {
				want = 200
			}
			if cp != want || cursor != "" {
				t.Fatalf("legacy repair cannot recover: %d %q", cp, cursor)
			}
		})
	}
}

func TestReviewHealth304WriteFailureAndConcurrentSnapshots(t *testing.T) {
	s := reviewService(t)
	// This case uses a fixed, read-only clock so concurrent snapshots are race-safe.
	now := time.Now()
	s.now = func() time.Time { return now }
	s.wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
	s.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return response(304, ``), nil })}
	reviewFetchAll(t, s)
	if _, err := s.db.Exec(`PRAGMA query_only=ON`); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		for i := 0; i < 10; i++ {
			_, err := s.Snapshot(context.Background(), "all", "", 20)
			if err != nil {
				t.Error(err)
				return
			}
		}
	})
	for _, c := range channels {
		if err := s.fetchPage(context.Background(), c.key, false); err == nil {
			t.Fatal("304 persistent failure not injected")
		}
	}
	wg.Wait()
	if snap := reviewSnapshot(t, s); snap.Status.State == "ok" {
		t.Fatal("failed 304 success write falsely healthy")
	}
	if _, err := s.db.Exec(`PRAGMA query_only=OFF`); err != nil {
		t.Fatal(err)
	}
	reviewFetchAll(t, s)
	if snap := reviewSnapshot(t, s); snap.Status.State != "ok" {
		t.Fatal("durable 304 recovery did not clear failure")
	}
}
