package equation

import (
	"context"
	"net/http"
	"testing"
)

func TestReviewRepair304CannotLoopWithoutProgress(t *testing.T) {
	s := reviewService(t)
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(110)}, NextCursor: "A"}, false)
	calls := 0
	s.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { calls++; return response(304, ``), nil })}
	if err := s.fetchPage(context.Background(), "pricechange", true); err == nil {
		t.Error("unconditional repair 304 accepted without advancing")
	}
	_ = s.fetchPage(context.Background(), "pricechange", true)
	if calls != 1 {
		t.Error("invalid 304 continuation keeps consuming repair budget")
	}
	if cp, target, cursor := checkpoint(t, s); cp != 100 || target != 110 || cursor != "A" {
		t.Fatal("invalid repair response mutated checkpoint")
	}
}
