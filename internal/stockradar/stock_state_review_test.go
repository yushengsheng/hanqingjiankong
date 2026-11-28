package stockradar

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/extreme"
	"marketwatch/internal/model"
)

func TestTimestampedPriceLessCloseFencesOlderActivePrices(t *testing.T) {
	start := time.UnixMilli(1795222809000)
	quoted, closed := start.Add(5*time.Minute), start.Add(5*time.Minute+2*time.Second)
	var events []model.Event
	s := New("", nil, extreme.DefaultConfig, recorderFunc(func(_ context.Context, e model.Event) error {
		events = append(events, e)
		return nil
	}), nil)
	loadTestCatalog(t, s, start)
	s.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
	s.ingest(priceFrame("AAPL", "125", "O", quoted.UnixMilli()), quoted)
	if v := s.statusAt(quoted); len(v.Gainers["5m"]) != 1 {
		t.Fatalf("test requires a real 5m move before the close: %+v", v)
	}
	s.ingest(fmt.Appendf(nil, `{"e":"price","rates":[{"s":"AAPL","p":null,"t":%d,"mp":"C"}]}`, closed.UnixMilli()), closed)
	want := ListItem{Symbol: "AAPL", State: "historical", Phase: "C", Price: 125, QuoteTime: formatTime(quoted), PriceKind: "price"}
	for _, ts := range []time.Time{quoted.Add(time.Second), closed} {
		if got := s.listAt("AAPL", 0, 1, closed).Items[0]; got != want {
			t.Fatalf("price-less close must preserve the original quote: got %+v; want %+v", got, want)
		}
		s.ingest(priceFrame("AAPL", "150", "O", ts.UnixMilli()), closed)
		if got := s.listAt("AAPL", 0, 1, closed).Items[0]; got != want {
			t.Errorf("active replay at %v crossed the close fence: %+v", ts, got)
		}
		if v := s.statusAt(closed); len(v.Gainers["5m"]) != 0 || v.FreshCount != 0 {
			t.Errorf("active replay at %v restored a live move: %+v", ts, v)
		}
		s.evaluate(context.Background(), closed)
		if len(events) != 0 {
			t.Errorf("active replay at %v reached the recorder: %+v", ts, events)
		}
	}
	// A real price on a closed row remains displayable at its own source time.
	s.ingest(priceFrame("AAPL", "124", "C", closed.UnixMilli()), closed)
	want.Price, want.QuoteTime = 124, formatTime(closed)
	if got := s.listAt("AAPL", 0, 1, closed).Items[0]; got != want {
		t.Errorf("valid closed price was lost: got %+v; want %+v", got, want)
	}
	resumed := closed.Add(time.Second)
	s.ingest(priceFrame("AAPL", "130", "PRE", resumed.UnixMilli()), resumed)
	if v := s.statusAt(resumed); len(v.Gainers["5m"]) != 1 || v.FreshCount != 1 {
		t.Fatalf("strictly newer active price did not resume against its real anchor: %+v", v)
	}
	s.evaluate(context.Background(), resumed)
	if len(events) != 1 || !events[0].AnchorTime.Equal(start) || !events[0].QuoteTime.Equal(resumed) {
		t.Fatalf("resumed quote did not reach the recorder with source provenance: %+v", events)
	}
}

func TestTimestampedCloseFenceSurvivesCheckpointAndReconnect(t *testing.T) {
	start := time.UnixMilli(1795222809000)
	closed := start.Add(time.Second)
	path := filepath.Join(t.TempDir(), "stocks.json")
	const catalog = `{"symbols":[{"symbol":"AAPL"},{"symbol":"SPY"}]}`
	s := New(path, nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(catalog), start); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	s.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
	s.ingest(priceFrame("AAPL", "", "C", closed.UnixMilli()), closed)
	s.ingest(priceFrame("SPY", "", "C", closed.UnixMilli()), closed)
	if err := s.saveCache(closed); err != nil {
		t.Fatal(err)
	}

	for _, restart := range []bool{false, true} {
		if restart {
			s = New(path, nil, nil, nil, nil)
			if err := s.loadCache(closed); err != nil {
				t.Fatal(err)
			}
			if err := s.replaceCatalog([]byte(catalog), closed); err != nil {
				t.Fatal(err)
			}
		} else {
			s.setConnected(false)
		}
		s.setConnected(true)
		// A reconnect alone and an active price replay at the close's source
		// timestamp cannot unclose a known quote or create an unseen price.
		for _, symbol := range []string{"AAPL", "SPY"} {
			s.ingest(priceFrame(symbol, "200", "O", closed.UnixMilli()), closed)
		}
		if q := s.listAt("AAPL", 0, 1, closed).Items[0]; q.State != "historical" || q.Phase != "C" || q.Price != 100 || q.QuoteTime != formatTime(start) {
			t.Errorf("restart=%t: close fence lost for known quote: %+v", restart, q)
		}
		if q := s.listAt("SPY", 0, 1, closed).Items[0]; q.State != "unavailable" || q.Price != 0 || q.QuoteTime != "" {
			t.Errorf("restart=%t: close fence lost for symbol without a price: %+v", restart, q)
		}
	}
	// A fresh new source quote can reopen after restart, against a real
	// same-feed 24h anchor from before the closed snapshot.
	now := start.Add(24 * time.Hour)
	s.ingest(priceFrame("AAPL", "200", "ON", now.UnixMilli()), now)
	if v := s.statusAt(now); v.FreshCount != 1 || len(v.Gainers["24h"]) != 1 || v.Gainers["24h"][0].Change != 100 {
		t.Fatalf("new price after restart did not use its real 24h anchor: %+v", v)
	}
}

func TestLastValidatedCatalogStillOffersFreshAnchoredMoveOnRefreshFailure(t *testing.T) {
	catalogAt := time.UnixMilli(1795222809000)
	now := catalogAt.Add(time.Hour)
	anchor := now.Add(-5 * time.Minute)
	var events []model.Event
	s := New("", nil, extreme.DefaultConfig, recorderFunc(func(_ context.Context, e model.Event) error {
		events = append(events, e)
		return nil
	}), nil)
	if s.usableCatalog(now) {
		t.Fatal("catalog missing before validation must not be usable")
	}
	loadTestCatalog(t, s, catalogAt)
	// Exercise the replacement and error-publishing path for an empty (invalid)
	// refresh without having to advance the real network scheduler for an hour.
	err := s.replaceCatalog([]byte(`{"symbols":[]}`), now)
	if err == nil {
		t.Fatal("empty refresh was accepted")
	}
	s.setCatalogError(err.Error())
	s.ingest(priceFrame("AAPL", "100", "O", anchor.UnixMilli()), anchor)
	s.ingest(priceFrame("AAPL", "125", "O", now.UnixMilli()), now)
	if v := s.statusAt(now); v.CatalogAt != formatTime(catalogAt) || v.CatalogError != err.Error() || len(v.Gainers["5m"]) != 1 {
		t.Fatalf("failed refresh hid the error or the last-good catalog/board: %+v", v)
	}
	s.evaluate(context.Background(), now)
	if len(events) != 1 || events[0].Symbol != "AAPL" || !events[0].AnchorTime.Equal(anchor) || !events[0].QuoteTime.Equal(now) {
		t.Fatalf("fresh ranked move from the last validated catalog did not reach the recorder: %+v", events)
	}
	s.clearCatalog("")
	if s.usableCatalog(now) {
		t.Fatal("explicitly cleared catalog must not be usable")
	}
}

func TestLateListingCutoffDiscardsPriceLessCloseButKeepsValidQuote(t *testing.T) {
	start := time.UnixMilli(1795222809000)
	cutoff, closed := start.Add(time.Second), start.Add(2*time.Second)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	s.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
	s.ingest(priceFrame("AAPL", "", "C", closed.UnixMilli()), closed)
	catalog := fmt.Appendf(nil, `{"symbols":[{"symbol":"AAPL","delistingTime":%d}]}`, cutoff.UnixMilli())
	if err := s.replaceCatalog(catalog, closed); err != nil {
		t.Fatal(err)
	}
	if row := s.listAt("AAPL", 0, 1, closed).Items[0]; row.State != "historical" || row.Price != 100 || row.QuoteTime != formatTime(start) || row.Phase != "O" {
		t.Fatalf("out-of-listing close changed the retained valid quote: %+v", row)
	}
	// Reactivation rejects old source rows and requires a new anchor; it
	// does not inherit either the previous fence or any previous samples.
	reactivated := closed.Add(5 * time.Minute)
	loadTestCatalog(t, s, reactivated)
	s.ingest(priceFrame("AAPL", "125", "O", reactivated.UnixMilli()), reactivated)
	if v := s.statusAt(reactivated); v.FreshCount != 0 {
		t.Fatalf("quote at the reactivation boundary became fresh: %+v", v)
	}
	now := reactivated.Add(time.Second)
	s.ingest(priceFrame("AAPL", "125", "O", now.UnixMilli()), now)
	if v := s.statusAt(now); v.FreshCount != 1 || len(v.Gainers["5m"]) != 0 {
		t.Fatalf("reactivated quote was blocked or inherited an earlier anchor: %+v", v)
	}
}

func TestCacheRejectsOutOfBoundsCloseFence(t *testing.T) {
	const now = int64(1795222809000) // setupCacheDecode's fixed load time
	const quoteAt = now - 1000
	for _, tc := range []struct {
		name string
		at   int64
	}{
		{"negative", -1}, {"at last price", quoteAt}, {"future", now + 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			row := fmt.Sprintf(`{"listing":{"symbol":"AAPL"},"quote":{"p":100,"t":%d,"mp":"O"},"close_at":%d}`, quoteAt, tc.at)
			if err := setupCacheDecode(t, row)(); err != errInvalidCache {
				t.Fatalf("invalid close fence %d: %v", tc.at, err)
			}
		})
	}
}
