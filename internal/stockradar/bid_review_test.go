package stockradar

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDirectoryLimitFromRevokedKeyFencesBothRESTPaths(t *testing.T) {
	var revoked atomic.Bool
	var directories, snapshots atomic.Int32
	first := make(chan struct{})
	release := make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("/directory", func(w http.ResponseWriter, r *http.Request) {
		if directories.Add(1) == 1 {
			close(first)
			<-release
			w.Header().Set("Retry-After", "360")
			w.WriteHeader(429)
			return
		}
		fmt.Fprint(w, `{"symbols":[{"symbol":"SNAP"}]}`)
	})
	mux.HandleFunc("/snapshot", func(w http.ResponseWriter, r *http.Request) { snapshots.Add(1) })
	server := httptest.NewServer(mux)
	defer server.Close()
	s := New("", func() (string, string, error) {
		if revoked.Load() {
			return strings.Repeat("b", 64), "new", nil
		}
		return strings.Repeat("a", 64), "old", nil
	}, nil, nil, nil)
	s.SetURLs(server.URL+"/directory", "ws://127.0.0.1:1/price")
	s.snapshotURL = server.URL + "/snapshot"
	// Don't give the settings poll a chance to cancel the transport before the
	// provider's rate limit arrives. Revision validation happens on the result.
	s.settingsInterval = time.Hour
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	select {
	case <-first:
	case <-time.After(2 * time.Second):
		close(release)
		t.Fatal("directory request did not start")
	}
	revoked.Store(true)
	close(release)
	time.Sleep(3 * snapshotPace)
	if directories.Load() != 1 || snapshots.Load() != 0 {
		t.Fatalf("old-key Retry-After lost: directory=%d snapshot=%d", directories.Load(), snapshots.Load())
	}
}

func TestLateCutoffRetainsValidDisplayHistoryAcrossRestart(t *testing.T) {
	for _, source := range []string{"bid", "snapshot"} {
		t.Run(source, func(t *testing.T) {
			now := time.UnixMilli(1770030200000)
			path := t.TempDir() + "/prices.json"
			s := New(path, nil, nil, nil, nil)
			if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL"}]}`), now.Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
			s.setConnected(true)
			cutoff := now.Add(-time.Second)
			good := cutoff.Add(-time.Second)
			link := &bidStream{active: true}
			if source == "bid" {
				s.ingestBid("AAPL", 42, good.UnixMilli(), link, good)
			} else {
				s.entries["AAPL"].snapshot = bidPoint{good.UnixMilli(), 42}
			}
			s.ingest(priceFrame("AAPL", "99", "O", now.UnixMilli()), now)
			v := fmt.Appendf(nil, `{"symbols":[{"symbol":"AAPL","delistingTime":%d}]}`, cutoff.UnixMilli())
			if err := s.replaceCatalog(v, now); err != nil {
				t.Fatal(err)
			}
			if err := s.saveCache(now); err != nil {
				t.Fatal(err)
			}
			restored := New(path, nil, nil, nil, nil)
			if err := restored.loadCache(now); err != nil {
				t.Fatal(err)
			}
			for _, scanner := range []*Scanner{s, restored} {
				row := scanner.listAt("AAPL", 0, 1, now).Items[0]
				if row.State != "historical" || row.Price != 42 || row.PriceKind != "bid" || (source == "bid" && row.QuoteTime != formatTime(good)) || (source == "snapshot" && (row.QueriedAt != formatTime(good) || row.QuoteTime != "")) {
					t.Errorf("cutoff invalidated unrelated historical %s: %+v", source, row)
				}
				if e := scanner.entries["AAPL"]; e.quote.Time != 0 || len(e.short.data) != 0 || len(e.long.data) != 0 {
					t.Error("disproved price or anchor survived cutoff")
				}
			}
		})
	}
}
