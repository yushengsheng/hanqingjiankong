package equation

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestWorkerFairGlobalPacingPollingAndCancellation(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return clock }
	s.wait = func(ctx context.Context, d time.Duration) error { clock = clock.Add(d); return ctx.Err() }
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	type call struct {
		ch     string
		latest bool
		at     time.Time
	}
	calls := []call{}
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if len(calls) > 0 && clock.Sub(calls[len(calls)-1].at) < time.Second {
			t.Fatal("global requests not paced >=1s")
		}
		ch := r.URL.Query().Get("channel")
		calls = append(calls, call{ch: ch, latest: r.URL.Query().Get("before") == "", at: clock})
		if len(calls) >= 18 {
			cancel()
		}
		if ch == "" {
			return response(404, `{}`), nil
		}
		w := testEvent(100 + int64(len(calls)))
		w.Time = clock.Format(time.RFC3339Nano)
		w.Channels = []string{ch}
		b, _ := json.Marshal(page{Items: []wireEvent{w}, NextCursor: "older"})
		return response(200, string(b)), nil
	})}
	if err = s.Run(ctx); err != nil && err != context.Canceled {
		t.Fatal(err)
	}
	counts := map[string]int{}
	last := map[string]time.Time{}
	for _, c := range calls {
		if c.ch != "" && c.ch != "all" && c.latest {
			if !last[c.ch].IsZero() && c.at.Sub(last[c.ch]) > 6*time.Second {
				t.Fatalf("channel %s starved for %s", c.ch, c.at.Sub(last[c.ch]))
			}
			last[c.ch] = c.at
			counts[c.ch]++
		}
	}
	for _, ch := range channels {
		if counts[ch.key] < 2 {
			t.Fatalf("latest channel starved: %+v", counts)
		}
	}
}
func TestRunCancellationClosesInflightTransportAndCloseWaits(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	arrived := make(chan struct{})
	exited := make(chan struct{})
	var once sync.Once
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		once.Do(func() { close(arrived) })
		<-r.Context().Done()
		close(exited)
		return nil, r.Context().Err()
	})}
	done := make(chan error, 1)
	go func() { done <- s.Run(context.Background()) }()
	select {
	case <-arrived:
	case <-time.After(2 * time.Second):
		t.Fatal("worker did not request")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("Close leaked HTTP request")
	}
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Close leaked worker")
	}
}
func TestRetryAfterSurvivesRestartAndDateForm(t *testing.T) {
	path := filepath.Join(t.TempDir(), "e.db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	s.wait = func(ctx context.Context, d time.Duration) error { now = now.Add(d); return nil }
	calls := 0
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		resp := response(429, `{}`)
		resp.Header.Set("Retry-After", "120")
		return resp, nil
	})}
	_, _, _, err = s.request(context.Background(), "/news?channel=pricechange", "")
	if err == nil {
		t.Fatal("429 accepted")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.now = func() time.Time { return now }
	s.wait = func(ctx context.Context, d time.Duration) error { now = now.Add(d); return nil }
	want := now.Add(120 * time.Second)
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if now.Before(want) {
			t.Fatalf("persisted Retry-After violated: %s < %s", now, want)
		}
		resp := response(503, `{}`)
		resp.Header.Set("Retry-After", now.Add(90*time.Second).Format(http.TimeFormat))
		return resp, nil
	})}
	_, _, _, _ = s.request(context.Background(), "/news?channel=major", "")
	var retry string
	if err = s.db.QueryRow(`SELECT value FROM meta WHERE key='retry_at'`).Scan(&retry); err != nil {
		t.Fatal(err)
	}
	at, err := time.Parse(time.RFC3339Nano, retry)
	if err != nil || at.Before(now.Add(90*time.Second)) {
		t.Fatalf("HTTP date Retry-After ignored: %s", retry)
	}
	_ = calls
}
