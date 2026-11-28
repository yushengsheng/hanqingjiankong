package stockradar

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCacheRestoresSnapshotWithoutRestoringFreshness(t *testing.T) {
	path := filepath.Join(t.TempDir(), "stocks.json")
	start := time.UnixMilli(1795222809000)
	s := New(path, nil, nil, nil, nil)
	catalog, err := os.ReadFile("testdata/exchange-info.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.replaceCatalog(catalog, start); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	frame, err := os.ReadFile("testdata/price.json")
	if err != nil {
		t.Fatal(err)
	}
	s.ingest(frame, start)
	if err = s.saveCache(start); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("cache not private: %v %v", info, err)
	}
	data, err := os.ReadFile(path)
	if err != nil || bytes.Contains(data, []byte("secret-key-or-revision")) {
		t.Fatalf("cannot read cache or credential present: %v", err)
	}
	restarted := New(path, nil, nil, nil, nil)
	if err = restarted.loadCache(start.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	restarted.setConnected(true)
	v := restarted.statusAt(start.Add(time.Second))
	if v.CatalogCount != 5 || v.HistoricalCount != 2 || v.FreshCount != 0 || v.UnavailableCount != 3 || v.CatalogAt != formatTime(start) {
		t.Fatalf("bad startup cache view: %+v", v)
	}
	if old, next := s.listAt("SPY", 0, 1, start).Items[0], restarted.listAt("SPY", 0, 1, start).Items[0]; old != next {
		t.Fatalf("cached close changed: %+v %+v", old, next)
	}
	now := start.Add(24 * time.Hour)
	restarted.ingest(priceFrame("AAPL", "160", "O", now.UnixMilli()), now)
	v = restarted.statusAt(now)
	if len(v.Losers["24h"]) != 1 || v.Losers["24h"][0].Symbol != "AAPL" {
		t.Fatalf("same-feed daily anchor not restored: %+v", v)
	}
	if _, err = os.Stat(path); err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0644); err != nil {
		t.Fatal(err)
	}
	bad := New(path, nil, nil, nil, nil)
	if err = bad.loadCache(now); err == nil || bad.statusAt(now).CatalogCount != 0 {
		t.Fatal("accepted cache with unsafe mode")
	}
}

func TestCacheDoesNotDiscardNewerDelayedPriceOnReconnect(t *testing.T) {
	now := time.UnixMilli(1795222809000)
	path := filepath.Join(t.TempDir(), "stocks.json")
	s := New(path, nil, nil, nil, nil)
	loadTestCatalog(t, s, now)
	s.ingest(priceFrame("AAPL", "100", "O", now.Add(-time.Hour).UnixMilli()), now)
	if err := s.saveCache(now); err != nil {
		t.Fatal(err)
	}
	s = New(path, nil, nil, nil, nil)
	if err := s.loadCache(now); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	loadTestCatalog(t, s, now)
	timestamp := now.Add(-15 * time.Minute)
	s.ingest(priceFrame("AAPL", "110", "ON", timestamp.UnixMilli()), now)
	if row := s.listAt("AAPL", 0, 1, now).Items[0]; row.State != "historical" || row.Price != 110 || row.QuoteTime != formatTime(timestamp) {
		t.Fatalf("newer delayed source price was discarded on restart: %+v", row)
	}
}

func TestCacheStopsAtRowLimitWithoutDecodingSurplus(t *testing.T) {
	var rows bytes.Buffer
	for i := 0; i < maxSymbols; i++ {
		fmt.Fprintf(&rows, `{"listing":{"symbol":"S%05d"}},`, i)
	}
	rows.WriteString(strings.Repeat(`{},`, 500_000))
	rows.WriteString(`{}`)
	load := setupCacheDecode(t, rows.String())
	assertBoundedDecode(t, load)
}

func TestCacheStopsAtAnchorLimitWithoutDecodingSurplus(t *testing.T) {
	const row = `{"listing":{"symbol":"AAPL"},"quote":{"t":1795222809000,"p":10,"mp":"O"},"anchors":[`
	load := setupCacheDecode(t, row+strings.Repeat(`[8,10],`, 800_000)+`[8,10]]}`)
	assertBoundedDecode(t, load)
}

func TestCacheRejectsExtraAnchorTupleValues(t *testing.T) {
	const row = `{"listing":{"symbol":"AAPL"},"quote":{"t":1795222809000,"p":10,"mp":"O"},"anchors":[`
	stamp := int64(1795222809000)<<3 | 3
	if err := setupCacheDecode(t, fmt.Sprintf(`%s[%d,10,99]]}`, row, stamp))(); err == nil {
		t.Fatal("accepted an anchor with surplus fields")
	}
}

func setupCacheDecode(t *testing.T, rows string) func() error {
	t.Helper()
	path := filepath.Join(t.TempDir(), "stocks.json")
	now := time.UnixMilli(1795222809000)
	raw := fmt.Appendf(nil, `{"version":1,"catalog_at":%d,"rows":[%s]}`, now.UnixMilli(), rows)
	if len(raw) > cacheLimit {
		t.Fatal("fixture must fit within the byte cap")
	}
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	s := New(path, nil, nil, nil, nil)
	return func() error {
		err := s.loadCache(now)
		if err != nil && s.statusAt(now).CatalogCount != 0 {
			t.Fatal("invalid cache installed partial rows")
		}
		return err
	}
}
