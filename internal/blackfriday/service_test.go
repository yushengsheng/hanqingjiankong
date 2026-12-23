package blackfriday

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestOneCheckPerBeijingDay(t *testing.T) {
	morning := time.Date(2026, 12, 1, 9, 0, 0, 0, beijing)
	due := time.Date(2026, 12, 1, 18, 0, 0, 0, beijing)
	yesterday := due.AddDate(0, 0, -1)
	tomorrow := due.AddDate(0, 0, 1)
	for _, tc := range []struct{ now, last, want time.Time }{
		{morning, time.Time{}, morning}, {morning, yesterday, due},
		{morning, yesterday.AddDate(0, 0, -1), morning},
		{morning.Add(2 * time.Hour), yesterday, due},
		{due.Add(-time.Second), yesterday, due},
		{due, yesterday, due}, {due.Add(time.Hour), yesterday, due.Add(time.Hour)},
		{due, morning, tomorrow}, {due.Add(time.Second), due, tomorrow},
		{due.Add(6 * time.Hour), due, tomorrow}, {tomorrow.Add(time.Second), due, tomorrow.Add(time.Second)},
	} {
		if got := nextCheck(tc.now.UTC(), tc.last.UTC()); !got.Equal(tc.want) {
			t.Fatalf("%v after %v: %v", tc.now, tc.last, got)
		}
	}
}

type publicTransport func(*http.Request) (*http.Response, error)

func (f publicTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

func TestPersistentFallbackWithdrawalAndExpiry(t *testing.T) {
	path := filepath.Join(t.TempDir(), "deals.json")
	now := time.Date(2026, 11, 27, 11, 0, 0, 0, beijing)
	d := Deal{Name: "Example", Cat: "VPS", Brand: "Example", Price: "$8", URL: "https://example.org/plan?aff=other&pid=7"}
	limited := d
	limited.Name = "Limited"
	limited.Price = "$9"
	limited.ExpiresAt = "2026-11-27T12:00:00+08:00"
	content, _ := json.Marshal(map[string]any{"items": []Deal{d, limited}, "updated": "2026-11-27 11:00"})
	status := 200
	var calls atomic.Int32
	newService := func() *Service {
		s := New(path, func(name string, data []byte) error { return os.WriteFile(name, data, 0600) })
		s.feeds = func(time.Time) []feed {
			return []feed{{name: "Example", url: "https://example.org/feed", parse: parseRadar}}
		}
		s.client.Transport = publicTransport(func(r *http.Request) (*http.Response, error) {
			calls.Add(1)
			return response(status, string(content)), nil
		})
		return s
	}
	s := newService()
	s.refresh(t.Context(), now)
	if got := s.snapshot(now); got.Stale || len(got.Items) != 2 || got.Items[0].URL != "https://example.org/plan?pid=7" {
		t.Fatalf("first refresh: %+v", got)
	}
	s = newService()
	if got := s.snapshot(now.Add(time.Hour)); len(got.Items) != 1 || calls.Load() != 1 {
		t.Fatal("restart or read unexpectedly fetched or kept an expired item")
	}
	status = 503
	s.refresh(t.Context(), now.Add(24*time.Hour))
	next := s.snapshot(now.Add(24 * time.Hour))
	if !next.Stale || len(next.Items) != 1 || next.Items[0].Kind != "待核实" || next.Sources[0].OK || next.Updated != now.Format(time.RFC3339) {
		t.Fatal("expected dated fallback")
	}
	if len(s.snapshot(now.Add(cacheLifetime)).Items) != 0 {
		t.Fatal("retained unavailable source indefinitely")
	}
	status = 200
	content = []byte(`{"updated":"2026-11-29","items":[]}`)
	s.refresh(t.Context(), now.Add(48*time.Hour))
	if got := s.snapshot(now.Add(48 * time.Hour)); got.Stale || len(got.Items) != 0 {
		t.Fatal("successful empty feed should remove withdrawn offers")
	}
}

func TestPreferOfficialKeepDistinctPlans(t *testing.T) {
	now := time.Now().In(beijing)
	s := New("", nil)
	s.feeds = func(time.Time) []feed {
		return []feed{{name: "生活404"}, {name: "GitHub（官方）", official: true}}
	}
	d := Deal{Name: "GitHub Copilot Fusion 用量 7 折", Cat: "AI 编程", Brand: "GitHub", URL: "https://example.com", Price: "7 折"}
	official := d
	official.Name = "GitHub Copilot Fusion 用量优惠"
	official.Price = "模型费减 30%"
	other := d
	other.Name = "GitHub Copilot 学生版"
	other.Price = "免费"
	s.state = history{now, map[string]result{"GitHub（官方）": {now, true, []Deal{official}}, "生活404": {now, true, []Deal{d, other}}}}
	got := s.snapshot(now)
	if len(got.Items) != 2 || !got.Items[0].Official || got.Items[1].Official || got.Items[0].Price != official.Price || got.Items[1].Name != other.Name {
		t.Fatal("bad merge")
	}
}

func TestRefreshCancellationAndNonblockingRead(t *testing.T) {
	s := New("", func(string, []byte) error { t.Error("interrupted run was committed"); return nil })
	s.feeds = func(time.Time) []feed { return []feed{{name: "slow", url: "https://example.org"}} }
	started := make(chan struct{})
	s.client.Transport = publicTransport(func(r *http.Request) (*http.Response, error) {
		close(started)
		<-r.Context().Done()
		return nil, r.Context().Err()
	})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("missing first check")
	}
	if !s.Snapshot().Refreshing {
		t.Fatal("refresh not visible")
	}
	s.refresh(ctx, time.Now())
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("worker did not exit")
	}
	if s.Snapshot().Checked != "" || s.Snapshot().Refreshing {
		t.Fatal("cancelled run marked complete")
	}
}

func TestRadarAndLinks(t *testing.T) {
	now := time.Date(2026, 11, 27, 12, 0, 0, 0, beijing)
	for _, bad := range []string{`{}`, `{"items":[],"updated":"2025-11-27"}`, `<html>`} {
		if _, err := parseRadar([]byte(bad), now); err == nil {
			t.Error("bad feed accepted")
		}
	}
	items, err := parseRadar([]byte(`{"updated":"2026-11-27","items":[{"name":"Claude Pro","expires":"2026-11-27"},{"name":"Old","expires":"2026-11-26"}]}`), now)
	if err != nil || len(items) != 1 || items[0].Brand != "Anthropic" || active(items[0], now.Add(12*time.Hour)) {
		t.Fatal("unexpected deadline or brand")
	}
	for _, link := range []string{"http://example.com", "javascript:bad", "https://localhost/", "https://example.org\\@test.invalid"} {
		if _, ok := normalize(Deal{Price: "$5", Cat: "VPS", Name: "X", URL: link}, now); ok {
			t.Error("unsafe external link accepted")
		}
	}
}

func TestSeasonalDeveloperDates(t *testing.T) {
	data := []byte(`deals:
  - name: Example
    url: https://example.org/
    category: design
    offer: "Black Friday 2026: 60% OFF all plans with code SALE (Nov 27 - Dec 30, 2026)"
    description: Example: plain text
  - name: Unknown
    offer: "50% OFF"
`)
	now := time.Date(2026, 11, 27, 11, 0, 0, 0, beijing)
	items, err := parseDeveloper(data, now)
	if err != nil || len(items) != 1 || items[0].Price != "减 60%" || items[0].Code != "SALE" || items[0].Expires != "2026-12-30" || items[0].Kind != "待核实" {
		t.Fatal("unexpected dated discount")
	}
	for _, other := range []time.Time{now.AddDate(0, 0, -1), now.AddDate(0, 1, 4)} {
		if items, err := parseDeveloper(data, other); err != nil || len(items) != 0 {
			t.Fatal("inactive discount shown")
		}
	}
	if !strings.Contains(developerFeed(now.AddDate(0, 2, 0)).url, "2026.yaml") {
		t.Fatal("January rollover")
	}
}
