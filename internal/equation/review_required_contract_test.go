package equation

import (
	"context"
	"net/http"
	"testing"
	"time"
)

// Deliberately red acceptance assertions against the copied candidate.
func TestReviewRequiredContract(t *testing.T) {
	t.Run("persistent_store_failure_must_not_be_ok", func(t *testing.T) {
		s := reviewService(t)
		for _, c := range channels {
			if e := s.commitPage(context.Background(), c.key, page{}, false, "tag", s.now()); e != nil {
				t.Fatal(e)
			}
		}
		if _, e := s.db.Exec(`PRAGMA query_only=ON`); e != nil {
			t.Fatal(e)
		}
		s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return response(200, `{"items":[]}`), nil })}
		for _, c := range channels {
			_ = s.fetchPage(context.Background(), c.key, false)
		}
		snap, e := s.Snapshot(context.Background(), "all", "", 20)
		if e != nil {
			t.Fatal(e)
		}
		if snap.Status.State == "ok" {
			t.Errorf("collector cannot durably write any page, but state=ok errors=%q,%q,%q", snap.Status.Channels[0].Error, snap.Status.Channels[1].Error, snap.Status.Channels[2].Error)
		}
	})
	t.Run("one_lost_gap_must_not_disable_future_repair", func(t *testing.T) {
		s := reviewService(t)
		mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
		mustPage(t, s, page{Items: []wireEvent{testEvent(110)}, NextCursor: "old-gap"}, false)
		mustPage(t, s, page{Items: []wireEvent{testEvent(108)}}, true)
		mustPage(t, s, page{Items: []wireEvent{testEvent(200)}, NextCursor: "recoverable-199"}, false)
		cp, target, cursor := checkpoint(t, s)
		if cursor == "" {
			t.Errorf("new recoverable interval discarded: checkpoint=%d target=%d cursor=%q", cp, target, cursor)
		}
	})
	t.Run("repair_must_reject_a_two_cursor_loop", func(t *testing.T) {
		s := reviewService(t)
		mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
		mustPage(t, s, page{Items: []wireEvent{testEvent(110)}, NextCursor: "A"}, false)
		mustPage(t, s, page{Items: []wireEvent{testEvent(108)}, NextCursor: "B"}, true)
		err := s.commitPage(context.Background(), "pricechange", page{Items: []wireEvent{testEvent(107)}, NextCursor: "A"}, true, "", time.Now())
		if err == nil {
			t.Error("A -> B -> A cursor loop accepted; no repair boundary or cycle guard")
		}
	})
}
