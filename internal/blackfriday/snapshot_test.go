package blackfriday

import (
	"fmt"
	"testing"
	"time"
)

func offerSet(now time.Time, count int) *Service {
	s := &Service{feeds: func(time.Time) []feed { return []feed{{name: "catalog"}} }}
	rows := make([]Deal, count)
	for i := range rows {
		rows[i] = Deal{Name: fmt.Sprintf("AI 编辑工具 %d", i), Brand: fmt.Sprintf("Brand %d", i%60), Cat: "AI 编程", Price: "首年半价", URL: fmt.Sprintf("https://example.org/plans/%d", i)}
	}
	s.state = history{Checked: now, Results: map[string]result{"catalog": {Success: now, OK: true, Items: rows}}}
	return s
}

func TestOfferViewTimeBoundaries(t *testing.T) {
	now := time.Date(2026, 11, 27, 21, 0, 0, 0, beijing)
	s := offerSet(now, 3)
	s.state.Results["catalog"].Items[0].ExpiresAt = now.Add(time.Minute).Format(time.RFC3339)
	s.state.Results["catalog"].Items[1].Expires = now.Format(time.DateOnly)
	first := s.snapshot(now)
	first.Items[2].Name = "edited"
	first.Sources[0].Count = 0
	for _, tc := range []struct {
		elapsed time.Duration
		count   int
		stale   bool
	}{
		{time.Second, 3, false}, {time.Minute, 2, false}, {3 * time.Hour, 1, false},
		{36 * time.Hour, 1, false}, {36*time.Hour + time.Nanosecond, 1, true},
		{72 * time.Hour, 0, true}, {time.Second, 3, false},
	} {
		got := s.snapshot(now.Add(tc.elapsed))
		if len(got.Items) != tc.count || got.Sources[0].Count != tc.count || got.Stale != tc.stale || tc.count > 0 && got.Items[tc.count-1].Name == "edited" {
			t.Fatalf("incorrect snapshot at %v", tc.elapsed)
		}
	}
}

func BenchmarkOfferSnapshot(b *testing.B) {
	now := time.Date(2026, 11, 27, 11, 0, 0, 0, beijing)
	s := offerSet(now, 240)
	s.snapshot(now)
	b.ReportAllocs()
	for b.Loop() {
		if got := s.snapshot(now.Add(time.Minute)); len(got.Items) != 240 {
			b.Fatal("incomplete view")
		}
	}
}
