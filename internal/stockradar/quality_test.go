package stockradar

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirectorySizedSnapshotPreservesFullDenominator(t *testing.T) {
	const count = 7959
	rows := make([]listing, count)
	for i := range rows {
		rows[i] = listing{Symbol: fmt.Sprintf("T%05d", i), Tradability: "BUY_SELL"}
	}
	body, err := json.Marshal(struct {
		Symbols []listing `json:"symbols"`
	}{rows})
	if err != nil {
		t.Fatal(err)
	}
	now := time.UnixMilli(1795222809000)
	path := filepath.Join(t.TempDir(), "stock-cache")
	s := New(path, nil, nil, nil, nil)
	if err = s.replaceCatalog(body, now); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	for _, r := range rows[:5288] {
		s.ingest(priceFrame(r.Symbol, "120.75", "C", now.Add(-time.Hour).UnixMilli()), now)
	}
	if err = s.saveCache(now); err != nil {
		t.Fatal(err)
	}
	next := New(path, nil, nil, nil, nil)
	if err = next.loadCache(now); err != nil {
		t.Fatal(err)
	}
	v := next.statusAt(now)
	if v.CatalogCount != count || v.HistoricalCount != 5288 || v.UnavailableCount != count-5288 || v.FreshCount != 0 {
		t.Fatalf("lost directory rows: %+v", v)
	}
	page := next.List("", count-4, 1000)
	if page.Total != count || len(page.Items) != 4 || page.Items[3].Symbol != rows[count-1].Symbol {
		t.Fatalf("wrong tail page: %+v", page)
	}
}

func TestInvalidRowsNeverPoisonAValidPriceOrHistory(t *testing.T) {
	start := time.UnixMilli(1795222809000)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	s.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
	later := start.Add(time.Second)
	frames := [][]byte{
		priceFrame("AAPL", "0", "O", later.UnixMilli()), priceFrame("AAPL", "-1", "O", later.UnixMilli()),
		priceFrame("AAPL", "Infinity", "O", later.UnixMilli()), priceFrame("AAPL", "NaN", "O", later.UnixMilli()),
		priceFrame("AAPL", "999", "O", later.Add(time.Millisecond).UnixMilli()), priceFrame("AAPL", "999", "O", start.Add(-time.Millisecond).UnixMilli()),
		[]byte(`{"e":"quote","rates":[{"s":"AAPL","p":"999","t":1795222810000,"mp":"O"}]}`),
		[]byte(`{"E":"price","rates":[{"s":"AAPL","p":"999","t":1795222810000,"mp":"O"}]}`),
		[]byte(`{"e":"price","rates":[{"s":"AAPL","p":"999","T":1795222810000,"mp":"O"}]}`),
		[]byte(`{"e":"price","rates":[{"s":"AAPL","p":"999","t":null,"mp":"O","lrc":"10"}]}`),
		[]byte(strings.Repeat(" ", maxFrameBytes+1)),
	}
	for _, frame := range frames {
		s.ingest(frame, later)
	}
	if v := s.listAt("AAPL", 0, 1, later).Items[0]; v.Price != 100 || v.QuoteTime != formatTime(start) || v.State != "fresh" {
		t.Fatalf("invalid row replaced known price: %+v", v)
	}
	valid := []byte(fmt.Sprintf(`{"e":"price","rates":[{"s":"AAPL","p":{},"t":%d,"mp":"O"},{"s":"AAPL","p":"101","t":%d,"mp":"O"}]}`, later.UnixMilli(), later.UnixMilli()))
	if !s.ingest(valid, later) || s.listAt("AAPL", 0, 1, later).Items[0].Price != 101 {
		t.Fatal("malformed row poisoned its entire batch")
	}
}

func TestAmbiguousPriceRowsCannotReplaceClosedPrice(t *testing.T) {
	start := time.UnixMilli(1795222809000)
	later := start.Add(time.Second)
	for _, tc := range []struct{ name, fields string }{
		{"numeric time followed by null", `"s":"AAPL","p":"999","t":%d,"t":null,"mp":"O"`},
		{"escaped duplicate time", `"s":"AAPL","p":"999","t":%d,"\u0074":null,"mp":"O"`},
		{"duplicate phase", `"s":"AAPL","p":"999","t":%d,"mp":"C","mp":"O"`},
		{"case alias for price", `"s":"AAPL","P":"999","t":%d,"mp":"O"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New("", nil, nil, nil, nil)
			if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL"},{"symbol":"SPY"}]}`), start); err != nil {
				t.Fatal(err)
			}
			s.setConnected(true)
			s.ingest(priceFrame("AAPL", "100", "C", start.UnixMilli()), start)
			before := s.listAt("AAPL", 0, 1, start).Items[0]
			bad := fmt.Sprintf(tc.fields, later.UnixMilli())
			mixed := fmt.Appendf(nil, `{"e":"price","rates":[{%s},{"s":"SPY","p":"60","t":%d,"mp":"O"}]}`, bad, later.UnixMilli())
			if !s.ingest(mixed, later) {
				t.Fatal("ambiguous row discarded a valid neighboring symbol")
			}
			if after := s.listAt("AAPL", 0, 1, later).Items[0]; after != before {
				t.Fatalf("ambiguous row replaced the last valid price: %+v", after)
			}
			if other := s.listAt("SPY", 0, 1, later).Items[0]; other.Price != 60 || other.State != "fresh" {
				t.Fatalf("valid neighboring symbol not updated: %+v", other)
			}
		})
	}
}

func TestAmbiguousPriceEnvelopeDoesNotUpdateQuotes(t *testing.T) {
	now := time.UnixMilli(1795222809000)
	for _, envelope := range []string{
		`{"e":"quote","e":"price","rates":[{"s":"AAPL","p":"999","t":%d,"mp":"O"}]}`,
		`{"e":"price","rates":[],"rates":[{"s":"AAPL","p":"999","t":%d,"mp":"O"}]}`,
		`{"e":"price","RATES":[{"s":"AAPL","p":"999","t":%d,"mp":"O"}]}`,
	} {
		s := New("", nil, nil, nil, nil)
		loadTestCatalog(t, s, now)
		if s.ingest(fmt.Appendf(nil, envelope, now.UnixMilli()), now) || s.statusAt(now).LastReceive != "" || s.statusAt(now).FreshCount != 0 {
			t.Errorf("ambiguous envelope published a quote or refreshed feed status: %s", envelope)
		}
	}
}
