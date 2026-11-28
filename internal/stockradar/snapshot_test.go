package stockradar

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestSnapshotTransportSafety(t *testing.T) {
	var redirectReached atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirectReached.Store(true); w.WriteHeader(500) }))
	defer target.Close()
	cases := []struct {
		name   string
		status int
		body   string
		wanted error
		delay  time.Duration
	}{
		{name: "missing", status: 200},
		{name: "redirect", status: 302, wanted: errSnapshot},
		{name: "body key rejection", status: 400, body: `{"code":-2015,"msg":"private"}`, wanted: errSnapshotKey},
		{name: "rate limit", status: 429, delay: 360 * time.Second},
		{name: "ban", status: 418, delay: 72 * time.Hour},
		{name: "crossed bid", status: 200, body: `{"symbol":"SNAP","bidPrice":"101","askPrice":"100"}`, wanted: errSnapshot},
		{name: "escaped duplicate key", status: 200, body: `{"symbol":"SNAP","bidPrice":"101","bid\u0050rice":"102","askPrice":"103"}`, wanted: errSnapshot},
		{name: "wrong symbol", status: 200, body: `{"symbol":"SPY","bidPrice":"101","askPrice":"103"}`, wanted: errSnapshot},
		{name: "oversize", status: 200, body: strings.Repeat(" ", 8193), wanted: errSnapshot},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.status == 302 {
					w.Header().Set("Location", target.URL)
				}
				if tc.status == 429 {
					w.Header().Set("Retry-After", "360")
				}
				w.WriteHeader(tc.status)
				fmt.Fprint(w, tc.body)
			}))
			defer first.Close()
			bid, err := readSnapshot(context.Background(), first.URL, strings.Repeat("a", 64), "SNAP")
			if bid != (bidPoint{}) || redirectReached.Load() {
				t.Fatalf("unsafe response accepted or forwarded: %+v", bid)
			}
			if tc.delay != 0 {
				var limit *catalogRateLimit
				if !errors.As(err, &limit) || limit.delay != tc.delay {
					t.Fatalf("incorrect delay for %v: %v", tc.delay, err)
				}
			} else if !errors.Is(err, tc.wanted) {
				t.Fatalf("got %v, wanted %v", err, tc.wanted)
			}
		})
	}
}

func TestSnapshotThrottleSurvivesKeyChange(t *testing.T) {
	var revoked atomic.Bool
	var snapshots, directories atomic.Int32
	const directory = `{"symbols":[{"symbol":"AAPL"},{"symbol":"SNAP"}]}`
	mux := http.NewServeMux()
	mux.HandleFunc("/directory", func(w http.ResponseWriter, r *http.Request) { directories.Add(1); fmt.Fprint(w, directory) })
	mux.HandleFunc("/snapshot", func(w http.ResponseWriter, r *http.Request) {
		snapshots.Add(1)
		w.Header().Set("Retry-After", "300")
		w.WriteHeader(429)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	s := New("", func() (string, string, error) {
		if revoked.Load() {
			return strings.Repeat("b", 64), "next", nil
		}
		return strings.Repeat("a", 64), "start", nil
	}, nil, nil, nil)
	s.SetURLs(server.URL+"/directory", "ws://127.0.0.1:1/price")
	s.snapshotURL = server.URL + "/snapshot"
	s.settingsInterval = 15 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	waitFor(t, func() bool { return s.Status().SnapshotError == errSnapshotRate.Error() })
	revoked.Store(true)
	waitFor(t, func() bool { return s.Status().CatalogError == "Binance Stocks directory refresh pending" })
	time.Sleep(3 * snapshotPace)
	if snapshots.Load() != 1 || directories.Load() != 1 || s.Status().UnavailableCount != 2 {
		t.Fatalf("rate boundary violated: quote=%d directory=%d", snapshots.Load(), directories.Load())
	}
}

func TestSnapshotCompletionCannotCrossListingFence(t *testing.T) {
	now := time.UnixMilli(1770030200000)
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL","listingTime":1}]}`), now); err != nil {
		t.Fatal(err)
	}
	target := s.nextSnapshotTarget(now)
	if target.entry == nil {
		t.Fatal("no initial target")
	}
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL","listingTime":2}]}`), now); err != nil {
		t.Fatal(err)
	}
	s.applySnapshot(snapshotResult{target: target, bid: bidPoint{now.UnixMilli(), 100}}, now)
	if got := s.List("AAPL", 0, 1).Items[0]; got.State != "unavailable" || got.Price != 0 {
		t.Fatalf("prior listing snapshot admitted: %+v", got)
	}
}

func TestEmptySnapshotDoesNotRemainCurrent(t *testing.T) {
	now := time.UnixMilli(1770030200000)
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"SNAP"}]}`), now); err != nil {
		t.Fatal(err)
	}
	target := s.nextSnapshotTarget(now)
	s.applySnapshot(snapshotResult{target: target, bid: bidPoint{now.UnixMilli(), 100}}, now)
	at := now.Add(snapshotRefresh)
	s.applySnapshot(snapshotResult{target: target}, at)
	r := s.listAt("SNAP", 0, 1, at).Items[0]
	if r.State != "historical" || r.Price != 100 || r.QueriedAt != formatTime(now) || r.QuoteTime != "" {
		t.Fatalf("an empty lookup must retain only historical snapshot: %+v", r)
	}
}
