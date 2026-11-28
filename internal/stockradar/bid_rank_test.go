package stockradar

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBidRankUsesOnlySameFeedLivePrices(t *testing.T) {
	start := time.Unix(1795575600, 0)
	now := start.Add(5 * time.Minute)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	s.setConnected(true)
	link := &bidStream{active: true}
	s.ingestBid("AAPL", 100, start.UnixMilli(), link, start)
	s.ingest(priceFrame("AAPL", "90", "ON", start.UnixMilli()), start)
	// A delayed original price and a current authenticated REST snapshot cannot
	// be used as either endpoint of the live bid calculation.
	s.ingest(priceFrame("AAPL", "70", "ON", now.Add(-time.Minute).UnixMilli()), now)
	s.entries["AAPL"].snapshot = bidPoint{At: now.UnixMilli(), Price: 500}
	if got := bidRows(t, s, now, "gainers", "5m"); len(got) != 0 {
		t.Fatalf("snapshot or stale bid entered the board: %+v", got)
	}
	s.ingestBid("AAPL", 110, now.UnixMilli(), link, now)
	got := bidRows(t, s, now, "gainers", "5m")
	if len(got) != 1 || got[0].Symbol != "AAPL" || got[0].Price != 110 || got[0].Change != 10 || got[0].QuoteTime != formatTime(now) {
		t.Fatalf("expected a 10%% move from genuine buy-bid endpoints; got %+v", got)
	}
	if v := s.statusAt(now); len(v.Gainers["5m"])+len(v.Losers["5m"]) != 0 {
		t.Fatal("bid prices leaked into the original board")
	}
	if len(bidRows(t, s, now, "gainers", "1h")) != 0 {
		t.Fatal("5m bid history cannot seed a 1h board")
	}
}

func TestBidRankReportsGenuineLookback(t *testing.T) {
	start := time.Unix(1795575600, 0)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	link := &bidStream{active: true}
	s.ingestBid("AAPL", 100, start.UnixMilli(), link, start)
	now := start.Add(5*time.Minute + 3*time.Second)
	s.ingestBid("AAPL", 75, now.UnixMilli(), link, now)
	raw, err := json.Marshal(s.statusAt(now))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		BidRank struct {
			Losers map[string][]struct {
				AnchorPrice float64 `json:"anchor_price"`
				AnchorTime  string  `json:"anchor_time"`
			} `json:"losers"`
		} `json:"bid_rank"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	rows := out.BidRank.Losers["5m"]
	if len(rows) != 1 || rows[0].AnchorPrice != 100 || rows[0].AnchorTime != formatTime(start) {
		t.Fatalf("lookback provenance lost or clock synthesized: %+v", rows)
	}
}

func TestBidRankDoesNotReviveStaleOrOldListing(t *testing.T) {
	start := time.Unix(1795575600, 0)
	now := start.Add(5 * time.Minute)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	old := &bidStream{active: true}
	s.ingestBid("AAPL", 95, start.Add(-time.Minute).UnixMilli(), old, start)
	s.ingestBid("AAPL", 110, now.UnixMilli(), old, now)
	checkEmpty := func(at time.Time) {
		t.Helper()
		v := s.statusAt(at).BidRank
		if len(v.Gainers["5m"])+len(v.Losers["5m"]) != 0 {
			t.Fatalf("ineligible rank at %s: %+v", at, v)
		}
	}
	checkEmpty(now)
	later := now.Add(5 * time.Minute)
	s.ingestBid("AAPL", 120, later.UnixMilli(), old, later)
	s.setConnected(false)
	if len(s.statusAt(later).BidRank.Gainers["5m"]) != 1 {
		t.Fatal("no live bid rank on independent socket")
	}
	checkEmpty(later.Add(FreshAge + time.Millisecond))
	old.active = false
	checkEmpty(later)
	newLink := &bidStream{active: true}
	s.ingestBid("AAPL", 999, later.UnixMilli(), newLink, later)
	checkEmpty(later)
	later = later.Add(time.Second)
	s.ingestBid("AAPL", 115, later.UnixMilli(), newLink, later)
	if len(s.statusAt(later).BidRank.Gainers["5m"]) != 1 {
		t.Fatal("post-reconnect genuine bid failed to resume rank")
	}
	if err := s.replaceCatalog([]byte(fmt.Sprintf(`{"symbols":[{"symbol":"AAPL","tradability":"BUY_SELL","listingTime":%d}]}`, later.UnixMilli())), later); err != nil {
		t.Fatal(err)
	}
	s.ingestBid("AAPL", 125, later.Add(time.Second).UnixMilli(), newLink, later.Add(time.Second))
	checkEmpty(later.Add(time.Second))
}

func TestBidRankRejectsReplayAfterListingOmission(t *testing.T) {
	start := time.Unix(1795575600, 0)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	oldLink := &bidStream{active: true}
	old := start.Add(time.Second)
	s.ingestBid("AAPL", 100, old.UnixMilli(), oldLink, old)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"MSFT"}]}`), old.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	relisted := old.Add(2 * time.Second)
	loadTestCatalog(t, s, relisted)

	link := &bidStream{active: true}
	s.ingestBid("AAPL", 100, old.UnixMilli(), link, relisted)
	s.ingest(priceFrame("AAPL", "100", "O", old.UnixMilli()), relisted)
	anchor := relisted.Add(time.Millisecond)
	s.ingestBid("AAPL", 110, anchor.UnixMilli(), link, anchor)
	now := old.Add(5 * time.Minute)
	s.ingestBid("AAPL", 120, now.UnixMilli(), link, now)
	s.ingest(priceFrame("AAPL", "120", "O", now.UnixMilli()), now)
	v := s.statusAt(now)
	if got := v.BidRank.Gainers["5m"]; len(got) != 0 {
		t.Fatalf("pre-removal bid replay became a relisted anchor: %+v", got)
	}
	if got := v.Gainers["5m"]; len(got) != 1 || got[0].Change != 20 {
		t.Fatalf("bid-only fence changed the original price rank: %+v", got)
	}

	now = anchor.Add(5 * time.Minute)
	s.ingestBid("AAPL", 132, now.UnixMilli(), link, now)
	if got := s.statusAt(now).BidRank.Gainers["5m"]; len(got) != 1 || got[0].AnchorPrice != 110 || got[0].AnchorTime != formatTime(anchor) || got[0].Change != 20 {
		t.Fatalf("relisted symbol did not rank from its fresh anchor: %+v", got)
	}
}

func TestBidListingFenceRejectsBidsAtPublication(t *testing.T) {
	for _, tc := range []struct {
		name, symbol, catalog string
		clear                 bool
	}{
		{name: "new symbol", symbol: "MSFT", catalog: `{"symbols":[{"symbol":"AAPL"},{"symbol":"MSFT"}]}`},
		{name: "changed listing time", symbol: "AAPL", catalog: `{"symbols":[{"symbol":"AAPL","listingTime":1}]}`},
		{name: "after clear", symbol: "AAPL", catalog: `{"symbols":[{"symbol":"AAPL"}]}`, clear: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Unix(1795575600, 0)
			s := New("", nil, nil, nil, nil)
			loadTestCatalog(t, s, start)
			if tc.clear {
				s.clearCatalog("")
			}
			at := start.Add(time.Second)
			if err := s.replaceCatalog([]byte(tc.catalog), at); err != nil {
				t.Fatal(err)
			}
			link := &bidStream{active: true}
			s.ingestBid(tc.symbol, 100, at.UnixMilli(), link, at)
			if v := s.statusAt(at); v.QuoteLiveCount != 0 {
				t.Fatal("bid at the listing publication boundary became live")
			}
			at = at.Add(time.Millisecond)
			s.ingestBid(tc.symbol, 110, at.UnixMilli(), link, at)
			if v := s.statusAt(at); v.QuoteLiveCount != 1 {
				t.Fatal("bid strictly after listing publication did not become live")
			}
		})
	}
}

func TestBidRankRejectsPreRemovalReplayAfterRestart(t *testing.T) {
	for _, name := range []string{"catalog_checkpoint", "empty_checkpoint", "invalid_checkpoint"} {
		t.Run(name, func(t *testing.T) {
			old := time.Unix(1795575600, 0)
			path := t.TempDir() + "/prices.json"
			s := New(path, nil, nil, nil, nil)
			loadTestCatalog(t, s, old)
			s.ingestBid("AAPL", 100, old.UnixMilli(), &bidStream{active: true}, old)
			if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"MSFT"}]}`), old.Add(time.Millisecond)); err != nil {
				t.Fatal(err)
			}
			relisted := old.Add(time.Second)
			loadTestCatalog(t, s, relisted)
			if name == "empty_checkpoint" {
				s.clearCatalog("")
			}
			// Checkpoint before any bid of the new listing. The legacy price
			// checkpoint has neither its bid fence nor a display bid to order by.
			if err := s.saveCache(relisted); err != nil {
				t.Fatal(err)
			}
			var wantErr error
			if name == "invalid_checkpoint" {
				if err := os.WriteFile(path, []byte(`{"version":1,"rows":`), 0600); err != nil {
					t.Fatal(err)
				}
				wantErr = errInvalidCache
			}

			restartedAt := relisted.Add(time.Second)
			s = New(path, nil, nil, nil, nil)
			if err := s.loadCache(restartedAt); err != wantErr {
				t.Fatalf("load cache: got %v, want %v", err, wantErr)
			}
			loadTestCatalog(t, s, restartedAt)
			link := &bidStream{active: true}
			s.ingestBid("AAPL", 100, old.UnixMilli(), link, restartedAt)
			// A price at the same pre-start source time must remain eligible
			// on the independent original-price path.
			s.ingest(priceFrame("AAPL", "100", "O", old.UnixMilli()), restartedAt)
			anchor := restartedAt.Add(time.Millisecond)
			s.ingestBid("AAPL", 110, anchor.UnixMilli(), link, anchor)
			now := old.Add(5 * time.Minute)
			s.ingestBid("AAPL", 120, now.UnixMilli(), link, now)
			s.ingest(priceFrame("AAPL", "125", "O", now.UnixMilli()), now)
			v := s.statusAt(now)
			if got := v.BidRank.Gainers["5m"]; len(got) != 0 {
				t.Fatalf("pre-removal replay seeded the post-restart bid rank: %+v", got)
			}
			if got := v.Gainers["5m"]; len(got) != 1 || got[0].Change != 25 {
				t.Fatalf("bid restart fence changed the original-price rank: %+v", got)
			}
			limits := [len(windows)]float64{10, 20, 30, 50}
			if got := s.alertOffers(now, time.Hour, limits); len(got) != 1 || got[0].event.Feed != Feed || got[0].event.AnchorPrice != 100 || got[0].event.Price != 125 {
				t.Fatalf("bid restart fence changed the original-price alert: %+v", got)
			}

			now = anchor.Add(5 * time.Minute)
			s.ingestBid("AAPL", 132, now.UnixMilli(), link, now)
			if got := s.statusAt(now).BidRank.Gainers["5m"]; len(got) != 1 || got[0].AnchorPrice != 110 || got[0].AnchorTime != formatTime(anchor) || got[0].Change != 20 {
				t.Fatalf("fresh post-restart 5m bids did not rank: %+v", got)
			}
		})
	}
}

func TestBidRankDoesNotUseCheckpointedBidAsAnchor(t *testing.T) {
	start := time.Unix(1795575600, 0)
	path := t.TempDir() + "/prices.json"
	s := New(path, nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	link := &bidStream{active: true}
	s.ingestBid("AAPL", 100, start.UnixMilli(), link, start)
	last := start.Add(5 * time.Minute)
	s.ingestBid("AAPL", 110, last.UnixMilli(), link, last)
	if got := s.statusAt(last).BidRank.Gainers["5m"]; len(got) != 1 {
		t.Fatalf("fixture did not establish a bid rank: %+v", got)
	}
	if err := s.saveCache(last); err != nil {
		t.Fatal(err)
	}

	restarted := New(path, nil, nil, nil, nil)
	restartedAt := last.Add(time.Second)
	if err := restarted.loadCache(restartedAt); err != nil {
		t.Fatal(err)
	}
	link = &bidStream{active: true}
	restarted.ingestBid("AAPL", 200, last.UnixMilli(), link, restartedAt)
	// A replay can be newer than the checkpointed display value but is
	// still ineligible at (or before) the restart boundary.
	restarted.ingestBid("AAPL", 210, restartedAt.UnixMilli(), link, restartedAt)
	if got := restarted.listAt("AAPL", 0, 1, restartedAt).Items; len(got) != 1 || got[0].State != "historical" || got[0].PriceKind != "bid" || got[0].Price != 110 || got[0].QuoteTime != formatTime(last) {
		t.Fatalf("replay displaced the checkpointed historical display: %+v", got)
	}
	now := last.Add(5 * time.Minute)
	restarted.ingestBid("AAPL", 120, now.UnixMilli(), link, now)
	if v := restarted.statusAt(now); v.QuoteLiveCount != 1 || len(v.BidRank.Gainers["5m"])+len(v.BidRank.Losers["5m"]) != 0 {
		t.Fatalf("checkpointed bid seeded the first post-restart rank: %+v", v.BidRank)
	}
}

func TestRunFencesBidReplayWhenStartupClearsCheckpoint(t *testing.T) {
	path := t.TempDir() + "/prices.json"
	replay := time.Now().Add(-time.Second)
	seed := New(path, nil, nil, nil, nil)
	loadTestCatalog(t, seed, replay)
	if err := seed.saveCache(replay); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"symbols":[{"symbol":"AAPL"}]}`)
	}))
	t.Cleanup(server.Close)
	var hasKey atomic.Bool
	s := New(path, func() (string, string, error) {
		if hasKey.Load() {
			return strings.Repeat("a", 64), "set", nil
		}
		return "", "unset", nil
	}, nil, nil, nil)
	s.SetURLs(server.URL, "ws"+strings.TrimPrefix(server.URL, "http")+"/price")
	startRunFixture(t, s)
	waitFor(t, func() bool { _, err := os.Stat(path); return os.IsNotExist(err) })
	hasKey.Store(true)
	waitFor(t, func() bool { return s.Status().CatalogCount == 1 })
	now := time.Now()
	if now.Sub(replay) > FreshAge {
		t.Fatal("fixture replay was already stale")
	}
	link := &bidStream{active: true}
	s.ingestBid("AAPL", 100, replay.UnixMilli(), link, now)
	s.ingestBid("AAPL", 120, replay.Add(5*time.Minute).UnixMilli(), link, replay.Add(5*time.Minute))
	if got := s.statusAt(replay.Add(5 * time.Minute)).BidRank.Gainers["5m"]; len(got) != 0 {
		t.Fatalf("startup with an unset key skipped the bid restart fence: %+v", got)
	}
}

func TestBidRankLongWindowsBounded(t *testing.T) {
	start := time.Unix(1795575600, 0)
	s := New("", nil, nil, nil, nil)
	loadTestCatalog(t, s, start)
	link := &bidStream{active: true}
	for m := range 1451 {
		now := start.Add(time.Duration(m) * time.Minute)
		s.ingestBid("AAPL", 100+float64(m), now.UnixMilli(), link, now)
	}
	now := start.Add(1450 * time.Minute)
	for _, w := range windows {
		rows := s.statusAt(now).BidRank.Gainers[w.name]
		if len(rows) != 1 || rows[0].QuoteTime != formatTime(now) || rows[0].AnchorTime != formatTime(now.Add(-w.duration)) {
			t.Fatalf("missing actual %s lookback: %+v", w.name, rows)
		}
	}
	e := s.entries["AAPL"]
	if len(e.bidShort.data) > 13 || len(e.bidLong.data) > 291 {
		t.Fatal("buy-bid history is unbounded")
	}
}

func bidRows(t *testing.T, s *Scanner, now time.Time, side, window string) []struct {
	Symbol    string  `json:"symbol"`
	Price     float64 `json:"price"`
	Change    float64 `json:"change"`
	QuoteTime string  `json:"quote_time"`
} {
	t.Helper()
	raw, err := json.Marshal(s.statusAt(now))
	if err != nil {
		t.Fatal(err)
	}
	var payload struct {
		BidRank map[string]map[string][]struct {
			Symbol    string  `json:"symbol"`
			Price     float64 `json:"price"`
			Change    float64 `json:"change"`
			QuoteTime string  `json:"quote_time"`
		} `json:"bid_rank"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatal(err)
	}
	return payload.BidRank[side][window]
}
