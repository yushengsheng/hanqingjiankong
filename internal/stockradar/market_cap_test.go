package stockradar

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func publishMarketCapFixture(t *testing.T, s *Scanner, now time.Time, rows string) {
	t.Helper()
	caps, err := decodeMarketCapFile(fmt.Appendf(nil, `{"version":1,"source":"Fixture","as_of":%q,"symbols":%s}`, formatTime(now), rows), now)
	if err != nil {
		t.Fatal(err)
	}
	caps.generation = "fixture"
	s.publishMarketCaps(caps, "ready")
}

func TestStockDirectoryOrdersExactMarketCapsAcrossPages(t *testing.T) {
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAA"},{"symbol":"ZZZ"}]}`), now); err != nil {
		t.Fatal(err)
	}
	publishMarketCapFixture(t, s, now, `{"AAA":1000000000000.00001,"ZZZ":1000000000000.00002}`)
	for offset, want := range []struct{ symbol, number string }{
		{"ZZZ", "1000000000000.00002"}, {"AAA", "1000000000000.00001"},
	} {
		page := s.listAt("", offset, 1, now)
		if len(page.Items) != 1 || page.Items[0].Symbol != want.symbol {
			t.Fatalf("page offset %d: got %+v, want %s", offset, page.Items, want.symbol)
		}
		encoded, err := json.Marshal(page.Items[0])
		if err != nil {
			t.Fatal(err)
		}
		var row map[string]json.RawMessage
		if err := json.Unmarshal(encoded, &row); err != nil {
			t.Fatal(err)
		}
		if got := string(row["market_cap_usd"]); got != want.number {
			t.Fatalf("%s: market_cap_usd = %s, want the exact JSON number %s", want.symbol, got, want.number)
		}
	}
}

func TestStockDirectoryNormalizesMarketCapSortKeys(t *testing.T) {
	now := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"ZA"},{"symbol":"AA"},{"symbol":"AB"},{"symbol":"AC"},{"symbol":"AD"},{"symbol":"AE"},{"symbol":"AF"},{"symbol":"AG"}]}`), now); err != nil {
		t.Fatal(err)
	}
	// 10.01 > 10 = 10 > 9.999 > 0.012 > 0.0101 > 0.01 > missing.
	// In particular, a normalized digit prefix sorts before its longer value.
	publishMarketCapFixture(t, s, now, `{"ZA":1001e-2,"AA":0.01000E+003,"AB":10,"AC":9.999,"AD":1.2e-2,"AE":0.0101,"AF":1e-2}`)
	for i, want := range []string{"ZA", "AA", "AB", "AC", "AD", "AE", "AF", "AG"} {
		if page := s.listAt("", i, 1, now); len(page.Items) != 1 || page.Items[0].Symbol != want {
			t.Fatalf("page offset %d: got %+v, want %s", i, page.Items, want)
		}
	}
}

func TestStockDirectoryDoesNotAttachCapsAcrossListingLifetimes(t *testing.T) {
	now := time.Unix(1795222809, 0)
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog(fmt.Appendf(nil, `{"symbols":[{"symbol":"NEW","listingTime":%d},{"symbol":"OLD","delistingTime":%d},{"symbol":"LIVE","listingTime":%d}]}`, now.UnixMilli()+1, now.UnixMilli(), now.UnixMilli()), now); err != nil {
		t.Fatal(err)
	}
	publishMarketCapFixture(t, s, now, `{"NEW":100,"OLD":200,"LIVE":1}`)
	got := s.listAt("", 0, 3, now)
	if got.MarketCapCount != 1 || len(got.Items) != 3 || got.Items[0].Symbol != "LIVE" || got.Items[0].MarketCapUSD != "1" || got.Items[1].MarketCapUSD != "" || got.Items[2].MarketCapUSD != "" {
		t.Fatalf("attached a cap from outside the known listing lifetime: %+v", got)
	}
}

func TestStockDirectoryOrdersByMarketCapBeforePaging(t *testing.T) {
	now := time.Unix(1795222809, 0)
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL"},{"symbol":"AA"},{"symbol":"BRK/B"},{"symbol":"BRK.B"},{"symbol":"SPY"},{"symbol":"WMT"},{"symbol":"WMB"},{"symbol":"ZZZ"}]}`), now); err != nil {
		t.Fatal(err)
	}
	publishMarketCapFixture(t, s, now, `{"AAPL":7000,"AA":10,"BRK/B":5000,"BRK-B":11000,"ZZZ":9000,"WMT":4000,"WMB":4000,"OUTSIDE":99999}`)
	assertPage := func(q string, offset, limit, total int, wantSymbols []string, wantCaps []json.Number) {
		t.Helper()
		page := s.listAt(q, offset, limit, now)
		gotSymbols, gotCaps := make([]string, 0, len(page.Items)), make([]json.Number, 0, len(page.Items))
		for _, row := range page.Items {
			gotSymbols, gotCaps = append(gotSymbols, row.Symbol), append(gotCaps, row.MarketCapUSD)
		}
		if page.Total != total || !reflect.DeepEqual(gotSymbols, wantSymbols) || !reflect.DeepEqual(gotCaps, wantCaps) {
			t.Fatalf("query %q offset %d limit %d: total %d, symbols %v, caps %v", q, offset, limit, page.Total, gotSymbols, gotCaps)
		}
	}
	assertPage("", 0, 3, 8, []string{"ZZZ", "AAPL", "BRK/B"}, []json.Number{"9000", "7000", "5000"})
	assertPage("", 3, 3, 8, []string{"WMB", "WMT", "AA"}, []json.Number{"4000", "4000", "10"})
	assertPage("", 6, 3, 8, []string{"BRK.B", "SPY"}, []json.Number{"", ""})
	assertPage("brk", 1, 1, 2, []string{"BRK.B"}, []json.Number{""})
	assertPage("BRK/", 0, 1, 1, []string{"BRK/B"}, []json.Number{"5000"})
	assertPage("", 999, 1, 8, []string{}, []json.Number{})
	assertPage("unmatched", 0, 20, 0, []string{}, []json.Number{})

	// The caller can catch a directory change using catalog_at even when the
	// import itself (and its generation) has not changed.
	later := now.Add(time.Second)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"OUTSIDE"},{"symbol":"AA"},{"symbol":"SPY"}]}`), later); err != nil {
		t.Fatal(err)
	}
	view := s.listAt("", 0, 2, later)
	if view.MarketCapGeneration != "fixture" || view.CatalogAt != formatTime(later) || view.MarketCapCount != 2 || view.Total != 3 || len(view.Items) != 2 || view.Items[0].Symbol != "OUTSIDE" || view.Items[1].Symbol != "AA" {
		t.Fatalf("ordering cache ignored replacement catalog: %+v", view)
	}
	s.clearCatalog("")
	view = s.listAt("", 0, 2, later)
	if view.MarketCapGeneration != "fixture" || view.CatalogAt != "" || view.Total != 0 || len(view.Items) != 0 || view.MarketCapCount != 0 {
		t.Fatalf("ordering cache retained removed listings: %+v", view)
	}
}
