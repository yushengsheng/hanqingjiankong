package stockradar

import (
	"bytes"
	"fmt"
	"runtime"
	"strings"
	"testing"
)

func TestCatalogStopsAtRecordLimitWithoutDecodingSurplus(t *testing.T) {
	var raw bytes.Buffer
	raw.WriteString(`{"symbols":[`)
	for i := 0; i < maxSymbols; i++ {
		fmt.Fprintf(&raw, `{"symbol":"S%d"},`, i)
	}
	// A compact but large surplus under the wire-size cap used to expand into
	// hundreds of thousands of decoded records before the count was checked.
	raw.WriteString(strings.Repeat(`{},`, 500_000))
	raw.WriteString(`{}]}`)
	assertBoundedDecode(t, func() error {
		rows, err := parseCatalog(raw.Bytes())
		if len(rows) != 0 {
			t.Error("oversized input returned a partial directory")
		}
		return err
	})
}

func assertBoundedDecode(t *testing.T, decode func() error) {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := decode(); err == nil {
		t.Fatal("expected rejection")
	}
	runtime.ReadMemStats(&after)
	const budget = 24 << 20
	allocated := after.TotalAlloc - before.TotalAlloc
	t.Logf("oversized input allocated %d bytes", allocated)
	if allocated > budget {
		t.Fatalf("rejecting oversized input allocated %d bytes (budget %d)", allocated, budget)
	}
}

func TestCatalogRetainsExactDocumentedMetadata(t *testing.T) {
	rows, err := parseCatalog([]byte(`{"symbols":[{"symbol":"SPY","tradability":"FUTURE_VALUE"},
		{"symbol":"BRK.B","Symbol":"ALIAS","listingTime":123,"ListingTime":999,"delistingTime":456,
		 "tradability":"SELL","overnightSupported":true,"extendedSession":true,"future":{"items":[false,null,{}]}}],
		"timezone":"UTC","total":2,"hasMore":false,"nextPageToken":"","nextCursor":null}`))
	if err != nil || len(rows) != 2 {
		t.Fatalf("complete directory rejected: %v", err)
	}
	if want := (listing{Symbol: "BRK.B", Listed: 123, Delisted: 456, Tradability: "SELL", Overnight: true, Extended: true}); rows[0] != want {
		t.Fatalf("raw fields not preserved: got %+v", rows[0])
	}
	if rows[1].Symbol != "SPY" || rows[1].Tradability != "" {
		t.Fatal("unknown tradability should neither omit a listing nor imply eligibility")
	}
}

func TestCatalogRejectsOverwrittenCompletenessFields(t *testing.T) {
	for _, tc := range []struct{ name, raw string }{
		{"symbols", `{"symbols":[],"symbols":[{"symbol":"AAPL"}]}`},
		{"total", `{"symbols":[{"symbol":"AAPL"}],"total":2,"total":1}`},
		{"hasMore", `{"symbols":[{"symbol":"AAPL"}],"hasMore":true,"hasMore":false}`},
		{"nextPageToken", `{"symbols":[{"symbol":"AAPL"}],"nextPageToken":"next","nextPageToken":""}`},
		{"listingTime", `{"symbols":[{"symbol":"AAPL","listingTime":1,"listingTime":2}]}`},
		{"wrong-case-only", `{"Symbols":[{"Symbol":"AAPL"}]}`},
		{"wrong-case-pagination", `{"symbols":[{"symbol":"AAPL"}],"HasMore":true}`},
		{"wrong-case-error-envelope", `{"symbols":[{"symbol":"AAPL"}],"Code":-2015}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseCatalog([]byte(tc.raw)); err == nil {
				t.Fatal("accepted ambiguous directory")
			}
		})
	}
}
