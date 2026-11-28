package extreme

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
)

func spotDirectoryFixture(t *testing.T) (*Scanner, *SpotDirectory) {
	t.Helper()
	d := NewSpotDirectory(localSpotClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, catalogFixture)
	}))
	if err := d.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	s := NewScanner(DefaultConfig(), nil, nil)
	s.SetSpotDirectory(d)
	s.setConnected("spot", true)
	s.setConnected("futures", true)
	return s, d
}

func spotTicker(event, symbol, close string, ts time.Time) rawTickerItem {
	return rawTickerItem{Event: event, Symbol: symbol, Close: close, Open: "100", QuoteVolume: "1000", OpenTime: ts.Add(-24 * time.Hour).UnixMilli(), EventTime: ts.UnixMilli(), CloseTime: ts.UnixMilli()}
}

func feedSpotTicker(t *testing.T, handle func([]byte) error, payload ...rawTickerItem) {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	if err := handle(b); err != nil {
		t.Fatal(err)
	}
}

func TestSpotDirectoryUsesExistingTickerBeforeRankingFilter(t *testing.T) {
	s, d := spotDirectoryFixture(t)
	recorder := &mockRecorder{}
	s.recorder = recorder
	now := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Second)
	feedSpotTicker(t, s.handleSpotMessage,
		spotTicker("1dTicker", "ETHBTC", "0.029001", now),
		spotTicker("1dTicker", "币安人生USDC", "0.003", now),
		spotTicker("1dTicker", "ETHUSDT", "165", now),
		spotTicker("1dTicker", "NOTMEMBERBTC", "102", now),
	)
	feedSpotTicker(t, s.handleFuturesMessage, spotTicker("24hrTicker", "BNBUSD", "1234", now))
	page := d.List("", 0, 50)
	rows := map[string]SpotDirectoryItem{}
	for _, item := range page.Items {
		rows[item.Symbol] = item
	}
	quote := now.Format(time.RFC3339Nano)
	if page.Total != 4 || rows["ETHBTC"].State != "fresh" || rows["ETHBTC"].Price != 0.029001 || rows["ETHBTC"].QuoteTime != quote || rows["币安人生USDC"].State != "fresh" || rows["币安人生USDC"].QuoteTime != quote || rows["BNBUSD"].State != "unavailable" || rows["BNBUSD"].Price != 0 {
		t.Fatalf("bad directory quote, timestamp or separation: %+v", page)
	}
	s.sampleAndEvaluate(t.Context(), now)
	st := s.Status()
	if st.SpotCount != 1 || st.FuturesCount != 0 || len(s.coins) != 1 || len(st.SpotGainers["24h"]) != 1 || st.SpotGainers["24h"][0].Symbol != "ETHUSDT" {
		t.Fatalf("existing USDT-only ranking or observation changed: %+v", st)
	}
	s.sampleAndEvaluate(t.Context(), now.Add(time.Second))
	if len(recorder.events) != 1 || recorder.events[0].Symbol != "ETHUSDT" || recorder.events[0].Window != "24h0m0s" || recorder.events[0].WebhookID != "" || len(s.lastAlerts) != 1 {
		t.Fatalf("directory affected the existing alert or cooldown: %+v, %+v", recorder.events, s.lastAlerts)
	}
}

func TestSpotDirectoryRealWebSocketFeedsExistingScanner(t *testing.T) {
	s, d := spotDirectoryFixture(t)
	s.setConnected("spot", false)
	s.setConnected("futures", false)
	mark := time.Now().UTC().Truncate(time.Millisecond).Add(-time.Second)
	wrote := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/spot" {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		up := websocket.Upgrader{}
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			wrote <- err
			return
		}
		defer conn.Close()
		wrote <- conn.WriteJSON([]rawTickerItem{spotTicker("1dTicker", "ETHBTC", "0.02", mark), spotTicker("1dTicker", "ETHUSDT", "130", mark)})
		_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, _, _ = conn.ReadMessage()
	}))
	defer server.Close()
	base := "ws" + strings.TrimPrefix(server.URL, "http")
	s.SetURLs(base+"/spot", base+"/futures")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- s.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("scanner did not stop after cancellation")
		}
	}()
	select {
	case err := <-wrote:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("fixture did not write an actual websocket frame")
	}
	check, timeout := time.NewTicker(5*time.Millisecond), time.NewTimer(time.Second)
	defer check.Stop()
	defer timeout.Stop()
	for {
		v := d.List("ETHBTC", 0, 50)
		if s.Status().SpotCount == 1 && v.Total == 1 && v.Items[0].State == "fresh" && v.Items[0].Price == 0.02 && v.Items[0].QuoteTime == mark.Format(time.RFC3339Nano) {
			return
		}
		select {
		case <-check.C:
		case <-timeout.C:
			t.Fatalf("websocket frame did not reach both read-only catalog and original scanner: %+v", v)
		}
	}
}

func TestSpotDirectoryPreservesLastPriceAcrossDisconnectWithoutRevalidatingReplay(t *testing.T) {
	s, d := spotDirectoryFixture(t)
	now := time.Now().UTC().Add(-time.Second).Truncate(time.Millisecond)
	first := spotTicker("1dTicker", "ETHBTC", "0.02", now)
	feedSpotTicker(t, s.handleSpotMessage, first, spotTicker("1dTicker", "BNBUSD", "275", now.Add(-3*time.Minute)))
	assert := func(symbol, state, quoteTime string, price float64) {
		t.Helper()
		p := d.List(symbol, 0, 50)
		if p.Total != 1 || p.Items[0].State != state || p.Items[0].QuoteTime != quoteTime || p.Items[0].Price != price {
			t.Fatalf("wrong quote state for %s: %+v", symbol, p)
		}
	}
	assert("BNBUSD", "historical", now.Add(-3*time.Minute).Format(time.RFC3339Nano), 275)
	assert("ETHBTC", "fresh", now.Format(time.RFC3339Nano), 0.02)
	s.setConnected("spot", false)
	assert("ETHBTC", "historical", now.Format(time.RFC3339Nano), 0.02)
	s.setConnected("spot", true)
	next := now.Add(time.Millisecond)
	badTime := spotTicker("1dTicker", "ETHBTC", "10", next)
	badTime.CloseTime = 0
	feedSpotTicker(t, s.handleSpotMessage, first, badTime,
		spotTicker("1dTicker", "ETHBTC", "10", now.Add(-time.Millisecond)),
		spotTicker("1dTicker", "ETHBTC", "10", now.Add(time.Minute)),
		spotTicker("24hrTicker", "ETHBTC", "10", next),
		spotTicker("1dTicker", "ETHBTC", "NaN", next),
		spotTicker("1dTicker", "ETHBTC", "+Inf", next),
		spotTicker("1dTicker", "ETHBTC", "0", next),
	)
	assert("ETHBTC", "historical", now.Format(time.RFC3339Nano), 0.02)
	feedSpotTicker(t, s.handleSpotMessage, spotTicker("1dTicker", "ETHBTC", "0.03", next))
	assert("ETHBTC", "fresh", next.Format(time.RFC3339Nano), 0.03)
}

// An in-memory transport lets the real catalog refresh and frame decoder run
// against one deterministic wall clock with no dependence on network timing.
func spotTransitionFixture(t *testing.T) (*Scanner, *SpotDirectory, func(string) time.Time) {
	t.Helper()
	var body string
	d := NewSpotDirectory(&http.Client{Transport: spotHTTPTransport(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})})
	refresh := func(next string) time.Time {
		t.Helper()
		body = next
		if err := d.refresh(t.Context()); err != nil {
			t.Fatal(err)
		}
		return time.Now()
	}
	refresh(catalogFixture)
	s := NewScanner(DefaultConfig(), nil, nil)
	s.SetSpotDirectory(d)
	s.setConnected("spot", true)
	return s, d, refresh
}

func assertSpotTransitionQuote(t *testing.T, d *SpotDirectory, base, quote, state string, price float64, at time.Time) {
	t.Helper()
	p := d.List("ETHBTC", 0, 1)
	var quoteTime string
	if !at.IsZero() {
		quoteTime = at.UTC().Format(time.RFC3339Nano)
	}
	if want := (SpotDirectoryItem{Symbol: "ETHBTC", BaseAsset: base, QuoteAsset: quote, State: state, Price: price, QuoteTime: quoteTime}); p.Total != 1 || p.Items[0] != want {
		t.Fatalf("directory offer = %+v, want %+v", p, want)
	}
}

func TestSpotDirectoryRejectsPreTransitionQuotesAfterIdentityChange(t *testing.T) {
	for _, tc := range []struct{ name, oldField, newField, base, quote string }{
		{"quote", `"quoteAsset":"BTC","status":"TRADING"`, `"quoteAsset":"EUR","status":"TRADING"`, "ETH", "EUR"},
		{"base", `"symbol":"ETHBTC","baseAsset":"ETH"`, `"symbol":"ETHBTC","baseAsset":"Eth·新"`, "Eth·新", "BTC"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, d, refresh := spotTransitionFixture(t)
				old := spotTicker("1dTicker", "ETHBTC", "0.03", time.Now())
				feedSpotTicker(t, s.handleSpotMessage, old, spotTicker("1dTicker", "BNBUSD", "276", time.Now()))
				assertSpotTransitionQuote(t, d, "ETH", "BTC", "fresh", 0.03, time.Now())
				time.Sleep(time.Second)
				next := strings.Replace(catalogFixture, tc.oldField, tc.newField, 1)
				transition := refresh(next)
				assertSpotTransitionQuote(t, d, tc.base, tc.quote, "unavailable", 0, time.Time{})
				if bnb := d.List("BNBUSD", 0, 1).Items[0]; bnb.State != "fresh" || bnb.Price != 276 {
					t.Fatalf("unrelated identity lost its quote: %+v", bnb)
				}
				// The ingest path accepts provider times up to 5 seconds ahead of
				// receipt. Do not be fooled by the same skew at a catalog change.
				boundary := transition.Add(5 * time.Second)
				time.Sleep(6 * time.Second)
				for _, tcTime := range []struct {
					name string
					e, c time.Time
				}{
					{"delayed", transition.Add(-time.Millisecond), transition.Add(-time.Millisecond)},
					{"same transition millisecond", transition, transition},
					{"skew boundary at E", boundary, boundary.Add(time.Millisecond)},
					{"skew boundary at C", boundary.Add(time.Millisecond), boundary},
				} {
					t.Log(tcTime.name)
					frame := spotTicker("1dTicker", "ETHBTC", "0.04", tcTime.e)
					frame.CloseTime = tcTime.c.UnixMilli()
					feedSpotTicker(t, s.handleSpotMessage, frame)
					assertSpotTransitionQuote(t, d, tc.base, tc.quote, "unavailable", 0, time.Time{})
				}
				// A subsequent refresh of the same identity neither extends nor
				// drops the original boundary.
				refresh(next)
				feedSpotTicker(t, s.handleSpotMessage, old)
				assertSpotTransitionQuote(t, d, tc.base, tc.quote, "unavailable", 0, time.Time{})
				post := boundary.Add(time.Millisecond)
				feedSpotTicker(t, s.handleSpotMessage, spotTicker("1dTicker", "ETHBTC", "0.05", post))
				assertSpotTransitionQuote(t, d, tc.base, tc.quote, "fresh", 0.05, post)
			})
		})
	}
}

func TestSpotDirectoryRejectsPreTransitionQuotesAfterRemovalAndReturn(t *testing.T) {
	for _, absence := range []time.Duration{time.Hour, 365 * 24 * time.Hour} {
		t.Run(absence.String(), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, d, refresh := spotTransitionFixture(t)
				old := spotTicker("1dTicker", "ETHBTC", "0.03", time.Now())
				feedSpotTicker(t, s.handleSpotMessage, old)
				time.Sleep(time.Hour)
				removed := strings.Replace(catalogFixture, `"quoteAsset":"BTC","status":"TRADING"`, `"quoteAsset":"BTC","status":"HALT"`, 1)
				refresh(removed)
				if p := d.List("ETHBTC", 0, 1); p.Total != 0 || len(d.quotes) != 0 {
					t.Fatalf("removed identity retained a row or cached quote: %+v", p)
				}
				time.Sleep(absence)
				readded := refresh(catalogFixture) // EXACT same symbol and assets.
				time.Sleep(6 * time.Second)
				for _, frame := range []rawTickerItem{
					old,
					spotTicker("1dTicker", "ETHBTC", "0.04", readded.Add(-time.Millisecond)),
					spotTicker("1dTicker", "ETHBTC", "0.04", readded),
					spotTicker("1dTicker", "ETHBTC", "0.04", readded.Add(5*time.Second)),
				} {
					feedSpotTicker(t, s.handleSpotMessage, frame)
					assertSpotTransitionQuote(t, d, "ETH", "BTC", "unavailable", 0, time.Time{})
				}
				post := readded.Add(5*time.Second + time.Millisecond)
				feedSpotTicker(t, s.handleSpotMessage, spotTicker("1dTicker", "ETHBTC", "0.05", post))
				assertSpotTransitionQuote(t, d, "ETH", "BTC", "fresh", 0.05, post)
			})
		})
	}
}
