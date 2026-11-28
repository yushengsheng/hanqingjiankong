package stockradar

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestOfficialCatalogRemainsDenominatorForSparsePriceBatches(t *testing.T) {
	s := New("", nil, nil, nil, nil)
	now := time.UnixMilli(1795222809000)
	catalog, err := os.ReadFile("testdata/exchange-info.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.replaceCatalog(catalog, now); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	frame, err := os.ReadFile("testdata/price.json")
	if err != nil {
		t.Fatal(err)
	}
	if !s.ingest(frame, now) {
		t.Fatal("official price frame not accepted")
	}
	got := s.statusAt(now)
	if got.CatalogCount != 5 || got.FreshCount != 1 || got.HistoricalCount != 1 || got.UnavailableCount != 3 || !got.Connected {
		t.Fatalf("incorrect directory coverage: %+v", got)
	}
	list := s.listAt("aa", 1, 1, now)
	if list.Total != 2 || len(list.Items) != 1 || list.Items[0].Symbol != "AAPL" || list.Items[0].Price != 170.5 || list.Items[0].Phase != "O" {
		t.Fatalf("incorrect sorted search/pagination: %+v", list)
	}
	closed := s.listAt("SPY", 0, 1, now).Items[0]
	if closed.State != "historical" || closed.QuoteTime != "2026-11-21T01:00:08.105Z" || closed.Price != 697.434 || closed.Phase != "C" {
		t.Fatalf("did not retain the actual closed snapshot: %+v", closed)
	}
	missing := s.listAt("XLF", 0, 1, now).Items[0]
	encoded, err := json.Marshal(missing)
	if err != nil || missing.State != "unavailable" || bytes.Contains(encoded, []byte(`"price"`)) || bytes.Contains(encoded, []byte(`"quote_time"`)) {
		t.Fatalf("invented fields for unavailable quote: %s (%v)", encoded, err)
	}
	later := now.Add(time.Minute)
	if !s.ingest(frame, later) {
		t.Fatal("valid repeat envelope rejected")
	}
	view := s.statusAt(later)
	if view.FreshCount != 0 || view.HistoricalCount != 2 || view.LastReceive == got.LastReceive || s.listAt("SPY", 0, 1, later).Items[0] != closed {
		t.Fatalf("repeat frame made stale data fresh or changed the reported close: %+v", view)
	}
}

func priceFrame(symbol, price, phase string, ts int64) []byte {
	return fmt.Appendf(nil, `{"e":"price","rates":[{"s":%q,"p":%q,"t":%d,"mp":%q}]}`, symbol, price, ts, phase)
}

func TestUntimestampedClosedPhaseRestrictsButDoesNotRewritePrice(t *testing.T) {
	now := time.Now()
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, now)
	s.ingest(priceFrame("AAPL", "99.5", "O", now.UnixMilli()), now)
	before := s.List("AAPL", 0, 1).Items[0]
	s.ingest([]byte(`{"e":"price","rates":[{"s":"AAPL","p":null,"t":null,"mp":"C"}]}`), now.Add(time.Second))
	s.ingest(priceFrame("AAPL", "101", "O", now.UnixMilli()), now.Add(2*time.Second))
	after := s.listAt("AAPL", 0, 1, now.Add(2*time.Second)).Items[0]
	if after.State != "historical" || after.Phase != "C" || after.Price != before.Price || after.QuoteTime != before.QuoteTime {
		t.Fatalf("restrictive phase revived or rewrote price: %+v", after)
	}
}

func TestCatalogFailureAndRelistingDoNotLeakHistory(t *testing.T) {
	now := time.Now()
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, now)
	s.ingest(priceFrame("AAPL", "125", "O", now.UnixMilli()), now)
	for _, bad := range []string{
		`{"symbols":[]}`,
		`{"symbols":[{"symbol":"AAPL"},{"symbol":"AAPL"}]}`,
		`{"symbols":[{"symbol":"AAPL"}],"total":2}`,
		`{"symbols":[{"symbol":"AAPL"}],"hasMore":true}`,
		`{"symbols":[{"symbol":"AAPL"}],"nextPageToken":"secret-echo"}`,
	} {
		if err := s.replaceCatalog([]byte(bad), now.Add(time.Second)); err == nil {
			t.Fatalf("accepted incomplete catalog: %s", bad)
		}
		if v := s.statusAt(now); v.CatalogCount != 1 || v.FreshCount != 1 {
			t.Fatalf("failed refresh replaced existing catalog: %+v", v)
		}
	}
	loadTestCatalog(t, s, now)
	if v := s.statusAt(now); v.FreshCount != 1 {
		t.Fatal("ordinary refresh lost quote")
	}
	if err := s.replaceCatalog(fmt.Appendf(nil, `{"symbols":[{"symbol":"AAPL","listingTime":%d}]}`, now.UnixMilli()), now); err != nil {
		t.Fatal(err)
	}
	if v := s.statusAt(now); v.CatalogCount != 1 || v.UnavailableCount != 1 {
		t.Fatalf("new listing inherited old quote: %+v", v)
	}
}

func TestDelistingRejectsPricesAtAndAfterCutoff(t *testing.T) {
	cutoff := time.UnixMilli(1795222809000)
	before := cutoff.Add(-time.Second)
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog(fmt.Appendf(nil, `{"symbols":[{"symbol":"AAPL","delistingTime":%d}]}`, cutoff.UnixMilli()), before); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	s.ingest(priceFrame("AAPL", "100", "O", before.UnixMilli()), before)
	for _, now := range []time.Time{cutoff, cutoff.Add(time.Second)} {
		s.ingest(priceFrame("AAPL", "200", "O", now.UnixMilli()), now)
		row := s.listAt("AAPL", 0, 1, now).Items[0]
		if row.State != "historical" || row.Price != 100 || row.QuoteTime != formatTime(before) {
			t.Fatalf("post-delist sample replaced original quote: %+v", row)
		}
		if got := s.snapshot(now).Rows[0]; got.Quote.Time != before.UnixMilli() {
			t.Fatalf("post-delist quote was checkpointed: %+v", got)
		}
	}
}

func TestCatalogReactivationKeepsPriceHistoricalUntilNewSourceQuote(t *testing.T) {
	cutoff := time.UnixMilli(1795222809000)
	before := cutoff.Add(-time.Second)
	reactivated := cutoff.Add(time.Second)
	s := New("", nil, nil, nil, nil)
	delisted := fmt.Appendf(nil, `{"symbols":[{"symbol":"AAPL","listingTime":1,"delistingTime":%d}]}`, cutoff.UnixMilli())
	active := []byte(`{"symbols":[{"symbol":"AAPL","listingTime":1,"delistingTime":null}]}`)
	if err := s.replaceCatalog(delisted, before); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	s.ingest(priceFrame("AAPL", "100", "O", before.UnixMilli()), before)
	if err := s.replaceCatalog(active, reactivated); err != nil {
		t.Fatal(err)
	}
	assertHistorical := func(now time.Time) {
		t.Helper()
		row := s.listAt("AAPL", 0, 1, now).Items[0]
		if row.State != "historical" || row.Price != 100 || row.QuoteTime != formatTime(before) {
			t.Fatalf("catalog or old source quote revived delisted row: %+v", row)
		}
	}
	assertHistorical(reactivated)
	now := reactivated.Add(time.Second)
	for _, ts := range []time.Time{before, cutoff, reactivated} {
		s.ingest(priceFrame("AAPL", "200", "O", ts.UnixMilli()), now)
		assertHistorical(now)
	}
	s.ingest(priceFrame("AAPL", "110", "O", now.UnixMilli()), now)
	if row := s.listAt("AAPL", 0, 1, now).Items[0]; row.State != "fresh" || row.Price != 110 || row.QuoteTime != formatTime(now) {
		t.Fatalf("new post-reactivation quote not accepted: %+v", row)
	}
}

func TestRestartDoesNotReopenTheRelistingSourceFence(t *testing.T) {
	cutoff := time.UnixMilli(1795222809000)
	before, restoredAt := cutoff.Add(-time.Second), cutoff.Add(2*time.Second)
	reactivated := cutoff.Add(time.Second)
	path := filepath.Join(t.TempDir(), "stocks.json")
	s := New(path, nil, nil, nil, nil)
	delisted := fmt.Appendf(nil, `{"symbols":[{"symbol":"AAPL","listingTime":1,"delistingTime":%d}]}`, cutoff.UnixMilli())
	active := []byte(`{"symbols":[{"symbol":"AAPL","listingTime":1}]}`)
	if err := s.replaceCatalog(delisted, before); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	s.ingest(priceFrame("AAPL", "100", "O", before.UnixMilli()), before)
	if err := s.replaceCatalog(active, reactivated); err != nil {
		t.Fatal(err)
	}
	if err := s.saveCache(reactivated); err != nil {
		t.Fatal(err)
	}
	next := New(path, nil, nil, nil, nil)
	if err := next.loadCache(restoredAt); err != nil {
		t.Fatal(err)
	}
	// Run accepts a newly discovered directory before starting its socket.
	if err := next.replaceCatalog(active, restoredAt); err != nil {
		t.Fatal(err)
	}
	next.setConnected(true)
	next.ingest(priceFrame("AAPL", "200", "O", cutoff.UnixMilli()), restoredAt)
	if row := next.listAt("AAPL", 0, 1, restoredAt).Items[0]; row.State != "historical" || row.Price != 100 || row.QuoteTime != formatTime(before) {
		t.Fatalf("restart revived an expired listing's source sample: %+v", row)
	}
}

func TestLateDelistingCutoffDiscardsInvalidCheckpointPriceAndAnchor(t *testing.T) {
	cutoff := time.UnixMilli(1795222809000)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, cutoff.Add(-time.Second))
	s.ingest(priceFrame("AAPL", "200", "O", cutoff.UnixMilli()), cutoff)
	checked := cutoff.Add(time.Second)
	if err := s.replaceCatalog(fmt.Appendf(nil, `{"symbols":[{"symbol":"AAPL","delistingTime":%d}]}`, cutoff.UnixMilli()), checked); err != nil {
		t.Fatal(err)
	}
	if row := s.listAt("AAPL", 0, 1, checked).Items[0]; row.State != "unavailable" || row.Price != 0 || row.QuoteTime != "" {
		t.Fatalf("catalog disproved the displayed quote: %+v", row)
	}
	if row := s.snapshot(checked).Rows[0]; row.Quote.Time != 0 || len(row.Anchors) != 0 {
		t.Fatalf("catalog disproved the checkpointed quote and anchor: %+v", row)
	}
}
