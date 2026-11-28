package stockradar

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDisplaySymbolsSharesDirectoryProjectionAndExactMembership(t *testing.T) {
	now := time.UnixMilli(1795222809000)
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AA"},{"symbol":"AAPL"},{"symbol":"BRK/B"},{"symbol":"NVDA"}]}`), now); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	s.ingest(priceFrame("NVDA", "149.8", "C", now.Add(-48*time.Hour).UnixMilli()), now)
	s.entries["AA"].snapshot = bidPoint{now.UnixMilli(), 11}
	s.entries["AAPL"].snapshot = bidPoint{now.UnixMilli(), 358.2}
	s.ingestBid("BRK/B", 501.25, now.UnixMilli(), &bidStream{active: true}, now)
	request := []string{"AAPL", "AA", "NVDA", "BRK/B", "AAP", "aapl", " AAPL", "AAPL*", "", strings.Repeat("A", 25)}
	for _, at := range []time.Time{now, now.Add(FreshAge + time.Millisecond), now.Add(snapshotAge + time.Millisecond)} {
		before := s.snapshot(at)
		statusBefore := s.statusAt(at)
		got := s.displaySymbolsAt(request, at)
		if len(got) != len(request) {
			t.Fatalf("display expanded beyond requested symbols: %d", len(got))
		}
		for i, row := range got {
			if row.Symbol != request[i] || !row.DisplayOnly {
				t.Fatalf("literal symbol/order/marker changed: %+v", row)
			}
			if i < 4 {
				page := s.listAt(request[i], 0, 200, at)
				var exact ListItem
				for _, item := range page.Items {
					if item.Symbol == request[i] {
						exact = item
					}
				}
				if row.ListItem != exact {
					t.Fatalf("watch display diverged from directory: %+v != %+v", row.ListItem, exact)
				}
			} else if row.Price != 0 || row.PriceKind != "" || row.QuoteTime != "" || row.QueriedAt != "" || row.State != "unavailable" {
				t.Fatalf("nonmember or malformed symbol acquired a quote: %+v", row)
			}
		}
		if got[0].Price != 358.2 || got[0].QuoteTime != "" || got[0].QueriedAt != formatTime(now) || got[2].QuoteTime != formatTime(now.Add(-48*time.Hour)) {
			t.Fatalf("snapshot and historical source time were confused: %+v", got)
		}
		if !reflect.DeepEqual(before, s.snapshot(at)) || !reflect.DeepEqual(statusBefore, s.statusAt(at)) {
			t.Fatal("display changed quote history or ranking state")
		}
	}
	// Returned rows are detached; callers cannot mutate the directory quote.
	got := s.DisplaySymbols([]string{"AAPL"})
	got[0].Price = 1
	if row := s.displaySymbolsAt([]string{"AAPL"}, now)[0]; row.Price != 358.2 {
		t.Fatalf("returned rows alias scanner state: %+v", row)
	}
}

func TestDisplaySymbolsDoesNotTraverseCatalogOrDirectoryOrdering(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	s := New("", nil, nil, nil, nil)
	// The directory order lock is deliberately unavailable. Exact watch reads
	// must not sort/filter pages or wait on that independent path.
	s.directoryMu.Lock()
	defer s.directoryMu.Unlock()
	s.entries["AAPL"] = &entry{snapshot: bidPoint{now.UnixMilli(), 358.2}}
	for i := range 8000 {
		s.entries[fmt.Sprintf("CAT%05d", i)] = &entry{}
	}
	done := make(chan []WatchDisplayItem, 1)
	go func() { done <- s.DisplaySymbols([]string{"AAPL", "AAP", "INVALID?"}) }()
	select {
	case got := <-done:
		if len(got) != 3 || got[0].Price != 358.2 || got[1].Price != 0 || got[2].Price != 0 {
			t.Fatalf("lookup escaped watchlist: %+v", got)
		}
	case <-time.After(time.Second):
		t.Fatal("watch display depends on directory traversal/ordering")
	}
	if s.directoryOrder != nil {
		t.Fatal("watch read built a whole-catalog order")
	}
}

func TestDisplaySymbolsDoesNotChangeOriginalRanksOrAlertOffers(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	start := now.Add(-5 * time.Minute)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	s.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
	s.ingest(priceFrame("AAPL", "125", "O", now.UnixMilli()), now)
	s.entries["AAPL"].snapshot = bidPoint{now.UnixMilli(), 400}
	limits := [len(windows)]float64{10, 20, 30, 50}
	before := s.statusAt(now)
	offersBefore := s.alertOffers(now, time.Hour, limits)
	if len(offersBefore) != 1 || offersBefore[0].event.Price != 125 {
		t.Fatal("fixture has no original-price alert witness")
	}
	for range 3 {
		row := s.displaySymbolsAt([]string{"AAPL"}, now)[0]
		if row.Price != 400 || row.State != "snapshot" {
			t.Fatalf("display fallback not exercised: %+v", row)
		}
	}
	if after := s.statusAt(now); !reflect.DeepEqual(before, after) {
		t.Fatal("display changed ranking eligibility or values")
	}
	if after := s.alertOffers(now, time.Hour, limits); !reflect.DeepEqual(offersBefore, after) {
		t.Fatal("display changed original alert identity or values")
	}
	s.ingest(priceFrame("AAPL", "", "C", now.UnixMilli()), now)
	row := s.displaySymbolsAt([]string{"AAPL"}, now)[0]
	if row.Price != 400 || len(s.alertOffers(now, time.Hour, limits)) != 0 {
		t.Fatalf("closed reference revived an alert: %+v", row)
	}
	if len(s.statusAt(now).Gainers["5m"]) != 0 {
		t.Fatal("closed original quote was promoted by display")
	}
	encoded, err := json.Marshal(row)
	if err != nil || strings.Contains(string(encoded), `"quote_time"`) || !strings.Contains(string(encoded), `"display_only":true`) {
		t.Fatalf("bad reference serialization: %s (%v)", encoded, err)
	}
}
