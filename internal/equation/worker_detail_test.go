package equation

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestWorkerDetailChannelsRoundRobinNewestPending(t *testing.T) {
	for _, sameReceived := range []bool{true, false} {
		name := "staggered_received"
		if sameReceived {
			name = "same_received"
		}
		t.Run(name, func(t *testing.T) {
			s, err := New(filepath.Join(t.TempDir(), "worker.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			start := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
			clock := start
			s.now = func() time.Time { return clock }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := map[int64]wireEvent{}
			wantNos := []int64{}
			for i, ch := range channels {
				base := int64((i + 1) * 100)
				// The highest ID is older; the two newest events tie on time.
				items := []wireEvent{}
				for _, offset := range []int64{2, 1, 3} {
					w := testEvent(base + offset)
					published := start.Add(-24 * time.Hour)
					if offset != 3 {
						published = published.Add(time.Minute)
					}
					w.Time = published.Format(time.RFC3339Nano)
					w.Channels = []string{ch.key}
					w.Data = map[string]any{"symbol": ch.key}
					items = append(items, w)
					events[w.No] = w
				}
				received := start.Add(-time.Hour)
				if !sameReceived {
					received = received.Add(time.Duration(i) * 10 * time.Minute)
				}
				if err := s.commitPage(ctx, ch.key, page{Items: items}, false, "", received); err != nil {
					t.Fatal(err)
				}
				if !sameReceived {
					// A late historical import must not outrank newer published events.
					if _, err := s.db.Exec(`UPDATE events SET received=? WHERE no=?`, received.Add(time.Minute).UnixNano(), base+3); err != nil {
						t.Fatal(err)
					}
				}
			}
			for _, offset := range []int64{2, 1, 3} {
				for i := range channels {
					wantNos = append(wantNos, int64((i+1)*100)+offset)
				}
			}
			detailNos := []int64{}
			detailChannels := []string{}
			s.wait = func(ctx context.Context, d time.Duration) error {
				if len(detailNos) == len(wantNos) {
					cancel()
					return ctx.Err()
				}
				clock = clock.Add(d)
				if clock.Sub(start) > time.Minute {
					t.Fatal("worker stalled with pending details")
				}
				return ctx.Err()
			}
			var lastRequest time.Time
			latest := map[string][]time.Time{}
			s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if !lastRequest.IsZero() && clock.Sub(lastRequest) != time.Second {
					t.Fatalf("pending backlog must use every paced slot: request gap %s", clock.Sub(lastRequest))
				}
				lastRequest = clock
				if ch := r.URL.Query().Get("channel"); ch != "" {
					latest[ch] = append(latest[ch], clock)
					return response(http.StatusNotModified, ""), nil
				}
				no, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/public/v1/news/"), 10, 64)
				if err != nil {
					t.Fatal(err)
				}
				w, ok := events[no]
				if !ok {
					t.Fatalf("unexpected detail request: %d", no)
				}
				detailNos = append(detailNos, no)
				detailChannels = append(detailChannels, w.Channels[0])
				b, err := json.Marshal(w)
				if err != nil {
					t.Fatal(err)
				}
				return response(http.StatusOK, string(b)), nil
			})}
			if err := s.Run(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("Run: %v", err)
			}
			if len(detailChannels) < 3 {
				t.Fatalf("too few details: %v", detailChannels)
			}
			if got := detailChannels[:3]; !reflect.DeepEqual(got, []string{"pricechange", "major", "tfmoves"}) {
				t.Fatalf("first three details must cover distinct channels: got %v", got)
			}
			if !reflect.DeepEqual(detailNos, wantNos) {
				t.Fatalf("details must rotate channels and order by published DESC,no DESC: got %v want %v", detailNos, wantNos)
			}
			for _, ch := range channels {
				times := latest[ch.key]
				if len(times) < 2 {
					t.Fatalf("latest channel starved: %s: %v", ch.key, times)
				}
				for i := 1; i < len(times); i++ {
					if gap := times[i].Sub(times[i-1]); gap > 6*time.Second {
						t.Fatalf("latest channel %s starved for %s", ch.key, gap)
					}
				}
				snap, err := s.Snapshot(context.Background(), ch.key, "", 50)
				if err != nil {
					t.Fatal(err)
				}
				if len(snap.Items) != 3 {
					t.Fatalf("channel %s lost events: %+v", ch.key, snap.Items)
				}
				for _, item := range snap.Items {
					if item.DetailState != "ready" || item.Data == nil || item.Data.Symbol != ch.key {
						t.Fatalf("detail not committed for %s: %+v", ch.key, item)
					}
				}
			}
		})
	}
}

func TestWorkerDetailSkipsIneligibleChannelsAndPreservesRepairFairness(t *testing.T) {
	for _, idle := range []string{"empty", "unavailable", "not_due"} {
		t.Run(idle, func(t *testing.T) {
			s, err := New(filepath.Join(t.TempDir(), "worker.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			start := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
			clock := start
			s.now = func() time.Time { return clock }
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events := map[int64]wireEvent{}
			for i, ch := range channels {
				items := []wireEvent{}
				if ch.key != "pricechange" || idle != "empty" {
					for n := int64(3); n > 0; n-- {
						w := testEvent(int64((i+1)*100) + n)
						w.Time = start.Add(-24 * time.Hour).Add(time.Duration(n) * time.Second).Format(time.RFC3339Nano)
						w.Channels = []string{ch.key}
						items = append(items, w)
						events[w.No] = w
					}
				}
				if err := s.commitPage(ctx, ch.key, page{Items: items}, false, "", start); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.db.Exec(`UPDATE channels SET cursor='older'; UPDATE events SET detail_state='unavailable' WHERE no IN (SELECT no FROM event_channels WHERE channel='major')`); err != nil {
				t.Fatal(err)
			}
			if idle == "unavailable" {
				_, err = s.db.Exec(`UPDATE events SET detail_state='unavailable' WHERE no IN (SELECT no FROM event_channels WHERE channel='pricechange')`)
			} else if idle == "not_due" {
				_, err = s.db.Exec(`UPDATE events SET detail_due=? WHERE no IN (SELECT no FROM event_channels WHERE channel='pricechange')`, start.Add(time.Hour).UnixNano())
			}
			if err != nil {
				t.Fatal(err)
			}
			details := 0
			s.wait = func(ctx context.Context, d time.Duration) error {
				if details == 3 {
					cancel()
					return ctx.Err()
				}
				clock = clock.Add(d)
				if clock.Sub(start) > time.Minute {
					t.Fatal("worker stalled despite eligible detail and repair work")
				}
				return ctx.Err()
			}
			spare := []string{}
			var lastRequest time.Time
			s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if !lastRequest.IsZero() && clock.Sub(lastRequest) != time.Second {
					t.Fatalf("idle channels wasted a paced slot: gap %s", clock.Sub(lastRequest))
				}
				lastRequest = clock
				if ch := r.URL.Query().Get("channel"); ch != "" {
					if r.URL.Query().Get("before") != "" {
						spare = append(spare, "repair:"+ch)
						return response(http.StatusOK, `{"items":[]}`), nil
					}
					return response(http.StatusNotModified, ""), nil
				}
				no, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/public/v1/news/"), 10, 64)
				if err != nil {
					t.Fatal(err)
				}
				w, ok := events[no]
				if !ok || w.Channels[0] != "tfmoves" {
					t.Fatalf("ineligible detail requested: %d", no)
				}
				details++
				spare = append(spare, "detail:tfmoves")
				b, err := json.Marshal(w)
				if err != nil {
					t.Fatal(err)
				}
				return response(http.StatusOK, string(b)), nil
			})}
			if err := s.Run(ctx); !errors.Is(err, context.Canceled) {
				t.Fatalf("Run: %v", err)
			}
			want := []string{"repair:pricechange", "detail:tfmoves", "repair:major", "detail:tfmoves", "repair:tfmoves", "detail:tfmoves"}
			if !reflect.DeepEqual(spare, want) {
				t.Fatalf("repair/detail fairness lost when skipping idle channels: got %v want %v", spare, want)
			}
			var ready int
			if err := s.db.QueryRow(`SELECT count(*) FROM events e JOIN event_channels c ON c.no=e.no WHERE c.channel='tfmoves' AND e.detail_state='ready'`).Scan(&ready); err != nil {
				t.Fatal(err)
			}
			if ready != 3 {
				t.Fatalf("eligible details not committed: %d", ready)
			}
		})
	}
}
