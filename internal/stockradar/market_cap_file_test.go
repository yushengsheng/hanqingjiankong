package stockradar

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStockDirectoryImportsPrivateSnapshot(t *testing.T) {
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "state.stock-market-caps.json")
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL"},{"symbol":"MSFT"},{"symbol":"SPY"}]}`), now); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	s.ingest(priceFrame("AAPL", "10", "O", now.UnixMilli()), now)
	page := func(q string, offset int, at time.Time) (map[string]any, []ListItem) {
		t.Helper()
		v := s.listAt(q, offset, 1, at)
		encoded, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var obj map[string]any
		if err := json.Unmarshal(encoded, &obj); err != nil {
			t.Fatal(err)
		}
		return obj, v.Items
	}
	put := func(data string) {
		t.Helper()
		if err := os.WriteFile(path+".tmp", []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(path+".tmp", path); err != nil {
			t.Fatal(err)
		}
	}
	s.refreshMarketCaps(path, now)
	before, rows := page("", 0, now)
	missing := before["items"].([]any)[0].(map[string]any)
	if before["market_cap_status"] != "absent" || before["market_cap_generation"] != "none" || rows[0].Symbol != "AAPL" || rows[0].Price != 10 || missing["market_cap_usd"] != nil {
		t.Fatalf("missing file did not retain alphabetical price directory: %+v", before)
	}
	put(`{"version":1,"source":"do-not-echo","as_of":"2026-11-23T00:00:00Z","symbols":{"AAPL":0}}`)
	s.refreshMarketCaps(path, now)
	invalid, rows := page("", 0, now)
	if invalid["market_cap_status"] != "invalid" || invalid["market_cap_error"] != "invalid_market_cap_snapshot" || invalid["market_cap_generation"] != "none" || invalid["market_cap_source"] != nil || rows[0].Symbol != "AAPL" {
		t.Fatalf("invalid first import changed ordering or exposed contents: %+v", invalid)
	}

	put(`{"version":1,"source":"Licensed test fixture","as_of":"2026-11-22T00:00:00Z","symbols":{"AAPL":500,"MSFT":700,"OUTSIDE":900}}`)
	s.refreshMarketCaps(path, now)
	after, rows := page("", 0, now)
	filtered, quote := page("AAPL", 0, now)
	generation := after["market_cap_generation"]
	statusJSON, err := json.Marshal(s.statusAt(now))
	if err != nil {
		t.Fatal(err)
	}
	var status map[string]any
	if err := json.Unmarshal(statusJSON, &status); err != nil {
		t.Fatal(err)
	}
	if after["market_cap_status"] != "ready" || after["market_cap_at"] != "2026-11-22T00:00:00Z" || after["market_cap_source"] != "Licensed test fixture" ||
		after["market_cap_count"] != float64(2) || filtered["market_cap_count"] != float64(2) ||
		generation == nil || generation == before["market_cap_generation"] || generation != filtered["market_cap_generation"] || generation != status["market_cap_generation"] ||
		rows[0].Symbol != "MSFT" || rows[0].MarketCapUSD != "700" || quote[0].Price != 10 || quote[0].State != "fresh" {
		t.Fatalf("wrong import or mutated quote: %+v; %+v; %+v", after, filtered, status)
	}
	stale, _ := page("", 0, now.Add(6*24*time.Hour))
	if stale["market_cap_status"] != "stale" || stale["market_cap_generation"] != generation {
		t.Fatalf("retained snapshot did not become stale after seven days: %+v", stale)
	}
	put(`{"version":1,"source":"do-not-echo","as_of":"2026-11-23T00:00:00Z","symbols":{"AAPL":10000,"AAPL":1}}`)
	s.refreshMarketCaps(path, now)
	failed, rows := page("", 0, now)
	if failed["market_cap_generation"] != generation || failed["market_cap_status"] != "stale" || failed["market_cap_source"] != after["market_cap_source"] ||
		failed["market_cap_error"] != "invalid_market_cap_snapshot" || rows[0].Symbol != "MSFT" {
		t.Fatalf("malformed refresh displaced usable snapshot or exposed contents: %+v", failed)
	}
	put(`{"version":1,"source":"Licensed test fixture","as_of":"2026-11-23T00:00:00Z","symbols":{"AAPL":990,"MSFT":700}}`)
	s.refreshMarketCaps(path, now)
	recovered, rows := page("", 0, now)
	s.refreshMarketCaps(path, now)
	unchanged, _ := page("", 0, now)
	if recovered["market_cap_generation"] == generation || recovered["market_cap_generation"] != unchanged["market_cap_generation"] ||
		recovered["market_cap_status"] != "ready" || recovered["market_cap_error"] != nil || rows[0].Symbol != "AAPL" || rows[0].MarketCapUSD != "990" {
		t.Fatalf("replacement failed to update order or unchanged poll invalidated it: %+v; %+v", recovered, unchanged)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	s.refreshMarketCaps(path, now)
	removed, rows := page("", 1, now)
	if removed["market_cap_status"] != "absent" || removed["market_cap_source"] != nil || removed["market_cap_count"] != float64(0) ||
		removed["market_cap_generation"] == recovered["market_cap_generation"] || rows[0].Symbol != "MSFT" || rows[0].MarketCapUSD != "" {
		t.Fatalf("explicit removal did not revert to unranked directory: %+v", removed)
	}
}
