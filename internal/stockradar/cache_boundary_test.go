package stockradar

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCacheRejectsQuoteAtDelistingCutoff(t *testing.T) {
	now := time.UnixMilli(1795222809000)
	cutoff := now.Add(-time.Second).UnixMilli()
	path := filepath.Join(t.TempDir(), "cache.json")
	body := fmt.Sprintf(`{"version":1,"catalog_at":%d,"rows":[{"listing":{"symbol":"AAPL","listingTime":1,"delistingTime":%d},"quote":{"p":42,"t":%d,"mp":"O"}}]}`, now.UnixMilli(), cutoff, cutoff)
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	s := New(path, nil, nil, nil, nil)
	if err := s.loadCache(now); err != errInvalidCache {
		t.Fatalf("inconsistent checkpoint not rejected: %v", err)
	}
	if page := s.listAt("AAPL", 0, 1, now); page.Total != 0 || len(page.Items) != 0 {
		t.Fatalf("inconsistent checkpoint published rows: %+v", page)
	}
}

func TestUntimestampedCloseRestrictsAfterCacheRestart(t *testing.T) {
	start := time.UnixMilli(1795222809000)
	path := filepath.Join(t.TempDir(), "cache.json")
	seed := New(path, nil, nil, nil, nil)
	loadTestCatalog(t, seed, start)
	seed.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
	if err := seed.saveCache(start); err != nil {
		t.Fatal(err)
	}
	s := New(path, nil, nil, nil, nil)
	at := start.Add(time.Second)
	if err := s.loadCache(at); err != nil {
		t.Fatal(err)
	}
	loadTestCatalog(t, s, at)
	s.ingest(priceFrame("AAPL", "110", "O", at.UnixMilli()), at)
	if row := s.listAt("AAPL", 0, 1, at).Items[0]; row.State != "fresh" || row.Price != 110 {
		t.Fatalf("expected genuinely new source quote: %+v", row)
	}
	closed := at.Add(time.Second)
	s.ingest([]byte(`{"e":"price","rates":[{"s":"AAPL","p":"120","t":null,"mp":"C"}]}`), closed)
	s.ingest(priceFrame("AAPL", "130", "O", at.UnixMilli()), closed)
	if row := s.listAt("AAPL", 0, 1, closed).Items[0]; row.State != "historical" || row.Phase != "C" || row.Price != 110 || row.QuoteTime != formatTime(at) {
		t.Fatalf("untimestamped close did not restrict without changing price or timestamp: %+v", row)
	}
}
