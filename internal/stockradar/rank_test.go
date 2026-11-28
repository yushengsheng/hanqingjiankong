package stockradar

import (
	"testing"
	"time"
)

func loadTestCatalog(t *testing.T, s *Scanner, now time.Time) {
	t.Helper()
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL","tradability":"BUY_SELL","overnightSupported":true,"extendedSession":true}]}`), now); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
}

func TestRankRequiresComparableRealSourcePoints(t *testing.T) {
	start := time.Unix(1795222800, 0)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	for i := 0; i <= 10; i++ {
		ts := start.Add(time.Duration(i) * 30 * time.Second)
		price := "100"
		if i == 10 {
			price = "110"
		}
		s.ingest(priceFrame("AAPL", price, "O", ts.UnixMilli()), ts)
	}
	now := start.Add(5 * time.Minute)
	v := s.statusAt(now)
	rows := v.Gainers["5m"]
	if len(rows) != 1 || rows[0].Symbol != "AAPL" || rows[0].Market != Market || !rows[0].Has5m || rows[0].Has1h || rows[0].Price != 110 || rows[0].Change < 9.99 || rows[0].Change > 10.01 {
		t.Fatalf("bad rank: %+v", v)
	}
	if len(v.Losers["5m"]) != 0 || len(s.statusAt(now.Add(21 * time.Second)).Gainers["5m"]) != 0 {
		t.Fatal("non-loser or expired rank leaked")
	}
	s.setConnected(false)
	if len(s.statusAt(now).Gainers["5m"]) != 0 {
		t.Fatal("disconnect retained live rank")
	}
	s.setConnected(true)
	s.ingest(priceFrame("AAPL", "999", "O", now.UnixMilli()), now)
	if v := s.statusAt(now); v.FreshCount != 0 || len(v.Gainers["5m"]) != 0 {
		t.Fatal("duplicate replay revived quote")
	}
	newer := now.Add(time.Second)
	s.ingest(priceFrame("AAPL", "111", "O", newer.UnixMilli()), newer)
	if v := s.statusAt(newer); v.FreshCount != 1 || len(v.Gainers["5m"]) != 1 {
		t.Fatal("new post-reconnect source quote must resume using the real anchor")
	}
}

func TestClosedOrOffWindowBaselineDoesNotPassShortWindow(t *testing.T) {
	start := time.Unix(1795222800, 0)
	for _, oldPhase := range []string{"C", "O"} {
		t.Run(oldPhase, func(t *testing.T) {
			s := New("", nil, nil, nil, nil)
			loadTestCatalog(t, s, start)
			s.ingest(priceFrame("AAPL", "100", oldPhase, start.UnixMilli()), start)
			now := start.Add(8 * time.Minute)
			s.ingest(priceFrame("AAPL", "200", "O", now.UnixMilli()), now)
			if v := s.statusAt(now); v.FreshCount != 1 || len(v.Gainers["5m"]) != 0 {
				t.Fatalf("synthetic lookback across unobserved gap: %+v", v)
			}
		})
	}
}

func Test24hUsesRealPriorPriceWithoutFillingClosure(t *testing.T) {
	start := time.Unix(1795222800, 0)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	s.ingest(priceFrame("AAPL", "40", "O", start.UnixMilli()), start)
	s.setConnected(false)
	s.setConnected(true)
	now := start.Add(24 * time.Hour)
	loadTestCatalog(t, s, now)
	s.ingest(priceFrame("AAPL", "20", "O", now.UnixMilli()), now)
	rows := s.statusAt(now).Losers["24h"]
	if len(rows) != 1 || rows[0].Change != -50 || rows[0].Has4h {
		t.Fatalf("bad 24h same-feed result: %+v", rows)
	}
}

func TestSparseInPhaseRanksWithoutWideningCurrentFreshness(t *testing.T) {
	start := time.Unix(1795222800, 0)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	// Rotation can leave minutes between genuine updates for one symbol.
	for i, sec := range []int{0, 97, 199, 301} {
		ts := start.Add(time.Duration(sec) * time.Second)
		p := "100"
		if i == 3 {
			p = "110"
		}
		s.ingest(priceFrame("AAPL", p, "O", ts.UnixMilli()), ts)
	}
	now := start.Add(301 * time.Second)
	if v := s.statusAt(now); len(v.Gainers["5m"]) != 1 || v.FreshCount != 1 {
		t.Fatalf("missing closely anchored sparse move: %+v", v)
	}
	if v := s.statusAt(now.Add(21 * time.Second)); len(v.Gainers["5m"]) != 0 || v.FreshCount != 0 {
		t.Fatalf("rotation widened source freshness: %+v", v)
	}
}

func TestIntradayHorizonsAreIndependentAcrossActivePhaseBoundary(t *testing.T) {
	start := time.Unix(1795222800, 0)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	for min := 0; min <= 240; min++ {
		now := start.Add(time.Duration(min) * time.Minute)
		p := "100"
		if min >= 180 {
			p = "200"
		}
		if min == 240 {
			p = "300"
		}
		s.ingest(priceFrame("AAPL", p, "O", now.UnixMilli()), now)
	}
	now := start.Add(4 * time.Hour)
	got := s.statusAt(now)
	for window, change := range map[string]float64{"1h": 50, "4h": 200} {
		rows := got.Gainers[window]
		if len(rows) != 1 || rows[0].Change != change {
			t.Fatalf("%s = %+v; want %v", window, rows, change)
		}
	}
	now = now.Add(time.Second)
	s.ingest(priceFrame("AAPL", "400", "POST", now.UnixMilli()), now)
	got = s.statusAt(now)
	if got.FreshCount != 1 || len(got.Gainers["1h"]) != 1 || len(got.Gainers["4h"]) != 1 {
		t.Fatalf("active session change lost real intraday anchors: %+v", got)
	}
}
