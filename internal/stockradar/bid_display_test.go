package stockradar

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestMissingPriceFilledBySnapshot(t *testing.T) {
	const key = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	seen := make(chan bool, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/sapi/v1/equity/market/exchangeInfo", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"symbols":[{"symbol":"BRK/B","tradability":"BUY_SELL"}]}`)
	})
	mux.HandleFunc("/sapi/v1/equity/market/quote", func(w http.ResponseWriter, r *http.Request) {
		select {
		case seen <- r.Method == "GET" && r.URL.Query().Get("symbol") == "BRK/B" && r.Header.Get("X-MBX-APIKEY") == key:
		default:
		}
		fmt.Fprint(w, `{"symbol":"BRK/B","bidPrice":"501.25","askPrice":"502.00"}`)
	})
	mux.HandleFunc("/equity/ws/price", func(w http.ResponseWriter, r *http.Request) {
		u := websocket.Upgrader{}
		c, err := u.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_, _, _ = c.ReadMessage()
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	s := New("", func() (string, string, error) { return key, "rev", nil }, nil, nil, nil)
	s.SetURLs(server.URL+"/sapi/v1/equity/market/exchangeInfo", "ws"+strings.TrimPrefix(server.URL, "http")+"/equity/ws/price")
	s.snapshotURL = server.URL + "/sapi/v1/equity/market/quote"
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = s.Run(ctx) }()
	defer func() { cancel(); <-done }()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		row := s.List("BRK/B", 0, 5)
		if len(row.Items) == 1 && row.Items[0].State == "snapshot" {
			var fields map[string]any
			data, _ := json.Marshal(row.Items[0])
			_ = json.Unmarshal(data, &fields)
			stamp, _ := fields["queried_at"].(string)
			if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil || fields["quote_time"] != nil || fields["price_kind"] != "bid" || row.Items[0].Price != 501.25 {
				t.Fatalf("snapshot misrepresented: %s", data)
			}
			if st := s.Status(); st.FreshCount != 0 || st.UnavailableCount != 0 || len(st.Gainers["5m"]) != 0 {
				t.Fatalf("snapshot is not a rank input: %+v", st)
			}
			select {
			case ok := <-seen:
				if !ok {
					t.Fatal("bad serialized request")
				}
			default:
				t.Fatal("did not use snapshot route")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("quote snapshot did not fill missing price: %+v", s.List("BRK/B", 0, 5))
}

func TestBidSnapshotHistoricalPersistence(t *testing.T) {
	now := time.UnixMilli(1770000200000)
	path := t.TempDir() + "/price-cache.json"
	s := New(path, nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL"},{"symbol":"SNAP"}]}`), now.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	s.ingest(priceFrame("AAPL", "100", "O", now.Add(-30*time.Second).UnixMilli()), now)
	link := &bidStream{active: true}
	s.ingestBid("AAPL", 102, now.Add(-time.Second).UnixMilli(), link, now)
	s.entries["AAPL"].snapshot = bidPoint{now.UnixMilli(), 101}
	s.entries["SNAP"].snapshot = bidPoint{now.UnixMilli(), 12}
	for _, tc := range []struct {
		at         time.Time
		state      string
		price      float64
		sourceTime bool
	}{{now, "fresh", 102, true}, {now.Add(FreshAge), "snapshot", 101, false}, {now.Add(snapshotAge + time.Second), "historical", 102, true}} {
		row := s.listAt("AAPL", 0, 5, tc.at).Items[0]
		if row.State != tc.state || row.Price != tc.price || (row.QuoteTime != "") != tc.sourceTime || (row.QueriedAt == "") != tc.sourceTime || row.PriceKind != "bid" {
			t.Fatalf("display priority/timestamp: %+v, want %+v", row, tc)
		}
	}
	if err := s.saveCache(now); err != nil {
		t.Fatal(err)
	}
	restored := New(path, nil, nil, nil, nil)
	closed := now.Add(48 * time.Hour)
	if err := restored.loadCache(closed); err != nil {
		t.Fatal(err)
	}
	rows := restored.listAt("", 0, 5, closed).Items
	aapl, snap := rows[0], rows[1]
	if aapl.State != "historical" || aapl.Price != 102 || aapl.QuoteTime != formatTime(now.Add(-time.Second)) || aapl.QueriedAt != "" || snap.State != "historical" || snap.Price != 12 || snap.QuoteTime != "" || snap.QueriedAt != formatTime(now) {
		t.Fatalf("historical bid and snapshot were not retained accurately: %+v %+v", aapl, snap)
	}
	if restored.entries["AAPL"].quote.Price != 100 || len(restored.entries["AAPL"].short.data) != 0 || len(restored.entries["AAPL"].long.data) != 0 {
		t.Fatal("display price changed the persisted ranking reference")
	}
}

func TestExtremeRankAndAlertUseOnlyOriginalPrice(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	s := New("", nil, nil, nil, nil)
	start := now.Add(-5 * time.Minute)
	loadTestCatalog(t, s, start)
	link := &bidStream{active: true}
	s.ingestBid("AAPL", 1, start.UnixMilli(), link, start)
	s.ingestBid("AAPL", 300, now.UnixMilli(), link, now)
	s.entries["AAPL"].snapshot = bidPoint{now.UnixMilli(), 400}
	limits := [len(windows)]float64{10, 20, 30, 50}
	status := s.statusAt(now)
	if len(status.BidRank.Gainers["5m"]) != 1 || len(status.Gainers["5m"]) != 0 || len(s.alertOffers(now, time.Hour, limits)) != 0 {
		t.Fatal("buy-bid data must contribute only to its own board, not original ranks or alerts")
	}
	s.ingest(priceFrame("AAPL", "100", "O", start.UnixMilli()), start)
	s.ingest(priceFrame("AAPL", "125", "O", now.UnixMilli()), now)
	rows := s.statusAt(now).Gainers["5m"]
	offers := s.alertOffers(now, time.Hour, limits)
	if len(rows) != 1 || rows[0].Change != 25 || len(offers) != 1 || offers[0].event.Price != 125 || offers[0].event.AnchorPrice != 100 || offers[0].event.Feed != Feed {
		t.Fatalf("original source no longer independent: %+v %+v", rows, offers)
	}
	if row := s.listAt("AAPL", 0, 1, now).Items[0]; row.Price != 300 || row.PriceKind != "bid" || row.State != "fresh" {
		t.Fatalf("original price displaced live bid: %+v", row)
	}
}
