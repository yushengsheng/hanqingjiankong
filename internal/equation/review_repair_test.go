package equation

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
)

func TestReviewLostGapCanRepairNewIntervalAcrossRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gap.db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(110)}, NextCursor: "old"}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(108)}}, true)
	mustPage(t, s, page{Items: []wireEvent{testEvent(200)}, NextCursor: "new"}, false)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cp, target, cursor := checkpoint(t, s)
	if cp != 100 || target != 200 || cursor != "new" {
		t.Fatalf("new repair not durably scheduled after lost gap: %d %d %q", cp, target, cursor)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(199), testEvent(110)}, NextCursor: "older"}, true)
	cp, target, cursor = checkpoint(t, s)
	if cp != 200 || target != 0 || cursor != "" {
		t.Fatalf("new interval could not finish independently: %d %d %q", cp, target, cursor)
	}
	if snap := reviewSnapshot(t, s); !snap.Status.Channels[0].GapPending || snap.Status.Channels[0].Error == "" {
		t.Fatal("historical lost warning was cleared by later success")
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(250)}, NextCursor: "third"}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(249), testEvent(200)}}, true)
	cp, _, cursor = checkpoint(t, s)
	if cp != 250 || cursor != "" {
		t.Fatal("subsequent independent repair frozen")
	}
}

func TestReviewRepairLoopBlockedAcrossRestartAndLatestSuccess(t *testing.T) {
	for _, loop := range []string{"A", "B"} {
		t.Run(loop, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "loop.db")
			s, err := New(path)
			if err != nil {
				t.Fatal(err)
			}
			mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
			mustPage(t, s, page{Items: []wireEvent{testEvent(110)}, NextCursor: "A"}, false)
			if loop == "B" {
				mustPage(t, s, page{Items: []wireEvent{testEvent(109)}, NextCursor: "B"}, true)
			}
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = New(path)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := json.Marshal(page{Items: []wireEvent{testEvent(108)}, NextCursor: "A"})
			calls := 0
			s.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return response(200, string(body)), nil })}
			if err = s.fetchPage(context.Background(), "pricechange", true); err == nil {
				t.Error("cross-restart cursor loop accepted")
			}
			if cp, target, _ := checkpoint(t, s); cp != 100 || target != 110 {
				t.Fatal("loop falsely completed repair")
			}
			mustPage(t, s, page{Items: []wireEvent{testEvent(120)}, NextCursor: "newer"}, false)
			if err = s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = New(path)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			s.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return response(200, string(body)), nil })}
			before := calls
			_ = s.fetchPage(context.Background(), "pricechange", true)
			if calls != before {
				t.Error("blocked repair still consumes requests after restart")
			}
			snap := reviewSnapshot(t, s)
			if !snap.Status.Channels[0].GapPending || snap.Status.Channels[0].Error == "" {
				t.Fatal("latest success hid blocked repair")
			}
		})
	}
}
func TestReviewRepairRejectsCrossPageJump(t *testing.T) {
	s := reviewService(t)
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(110)}, NextCursor: "A"}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(109)}, NextCursor: "B"}, true)
	if err := s.commitPage(context.Background(), "pricechange", page{Items: []wireEvent{testEvent(110), testEvent(100)}}, true, "", s.now()); err == nil {
		t.Fatal("page jumped backwards to head and falsely crossed checkpoint")
	}
	cp, _, _ := checkpoint(t, s)
	if cp != 100 {
		t.Fatal("jump advanced checkpoint")
	}
}
func TestReviewRepairLongChainAndHardBudget(t *testing.T) {
	for _, finish := range []bool{true, false} {
		t.Run(fmt.Sprint(finish), func(t *testing.T) {
			s := reviewService(t)
			mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
			mustPage(t, s, page{Items: []wireEvent{testEvent(1000)}, NextCursor: "cursor-0"}, false)
			// A valid 32-page chain must not be rejected just for using multiple pages.
			limit := 32
			if !finish {
				limit = 300
			}
			rejected := false
			for i := 0; i < limit; i++ {
				p := page{Items: []wireEvent{testEvent(999 - int64(i))}, NextCursor: fmt.Sprintf("cursor-%d", i+1)}
				if finish && i == limit-1 {
					p.Items = append(p.Items, testEvent(100))
					p.NextCursor = ""
				}
				if err := s.commitPage(context.Background(), "pricechange", p, true, "", s.now()); err != nil {
					rejected = true
					break
				}
			}
			cp, _, _ := checkpoint(t, s)
			if finish {
				if rejected || cp != 1000 {
					t.Fatal("normal long chain rejected")
				}
			} else {
				if !rejected || cp != 100 {
					t.Fatalf("repair chain was not bounded without false completion: rejected=%t cp=%d", rejected, cp)
				}
				if snap := reviewSnapshot(t, s); !snap.Status.Channels[0].GapPending || snap.Status.Channels[0].Error == "" {
					t.Fatal("budget exhaustion not exposed as pending gap")
				}
			}
		})
	}
}
