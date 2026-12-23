package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

const equityMetadata = `{"symbols":[{"symbol":"QQQUSDT","pair":"QQQUSDT","baseAsset":"QQQ","quoteAsset":"USDT","marginAsset":"USDT","status":"TRADING","contractType":"TRADIFI_PERPETUAL","underlyingType":"EQUITY","underlyingSubType":["TradFi"]}]}`

func equityCatalog(symbols ...string) string {
	item := strings.TrimSuffix(strings.TrimPrefix(equityMetadata, `{"symbols":[`), `]}`)
	rows := make([]string, len(symbols))
	for i, symbol := range symbols {
		rows[i] = strings.ReplaceAll(item, "QQQ", symbol)
	}
	return `{"symbols":[` + strings.Join(rows, ",") + `]}`
}

func TestBinanceEquityExactPairPrecedesAlias(t *testing.T) {
	catalog := equityCatalog("QQQ", "QQQUSDT")
	client := &http.Client{Transport: marketTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/fapi/v1/exchangeInfo" || r.URL.ForceQuery || r.URL.RawQuery != "" {
			t.Fatal("unexpected metadata request")
		}
		return publicResponse(http.StatusOK, catalog)
	})}
	p := NewBinanceEquity("https://example.invalid", client)
	for input, want := range map[string]string{"QQQ": "QQQUSDT", "QQQUSDT": "QQQUSDT", "QQQUSDTUSDT": "QQQUSDTUSDT"} {
		if got, err := p.resolve(t.Context(), input); err != nil || got != want {
			t.Errorf("resolve(%q) = %q, %v, want %q", input, got, err, want)
		}
	}
}

func TestBinanceEquityHourly(t *testing.T) {
	now := time.Date(2026, 10, 16, 14, 23, 0, 0, time.UTC)
	end := now.Truncate(time.Hour).UnixMilli() - 1
	hour := time.Hour.Milliseconds()
	bar := func(at int64, close int) string {
		return fmt.Sprintf(`[%d,"100","110","95","%d","1",%d]`, at-hour+1, close, at)
	}
	body := "[" + bar(end-hour, 97) + "," + bar(end, 108) + "]"
	lookups, downloads := 0, 0
	client := &http.Client{Transport: marketTransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/fapi/v1/exchangeInfo":
			lookups++
			catalog := strings.Replace(equityCatalog("BTC", "QQQ"), "TRADIFI_PERPETUAL", "PERPETUAL", 1)
			return publicResponse(http.StatusOK, catalog)
		case "/fapi/v1/klines":
			downloads++
			q := r.URL.Query()
			if q.Get("symbol") != "QQQUSDT" || q.Get("interval") != "1h" || q.Get("limit") != "169" || q.Get("endTime") != fmt.Sprint(end) {
				t.Fatal("unexpected perpetual kline query")
			}
			return publicResponse(http.StatusOK, body)
		default:
			t.Fatal("unexpected market for equity history")
			return nil, nil
		}
	})}
	api := NewBinanceEquity("https://futures.test", client)
	for _, symbol := range []string{"BTCUSDT", "UNKNOWN"} {
		if _, err := api.Hourly(t.Context(), symbol, now); err == nil || downloads != 0 {
			t.Fatal("requested an unlisted or non-equity contract")
		}
	}
	for _, symbol := range []string{"QQQ", "QQQUSDT"} {
		prices, err := api.Hourly(t.Context(), symbol, now)
		if err != nil || len(prices) != 2 || prices[0] != 97 || prices[1] != 108 {
			t.Fatal("unexpected perpetual closing prices")
		}
	}
	if lookups != 1 || downloads != 2 {
		t.Fatal("expected cached equity metadata and independent chart requests")
	}
	for name, bad := range map[string]string{
		"gap":        "[" + bar(end-2*hour, 100) + "," + bar(end, 108) + "]",
		"open":       "[" + bar(end+hour, 100) + "]",
		"above high": "[" + bar(end, 111) + "]",
		"below low":  "[" + bar(end, 94) + "]",
	} {
		body = bad
		if _, err := api.Hourly(t.Context(), "QQQ", now); !errors.Is(err, errResponse) {
			t.Errorf("incorrect validation for %s", name)
		}
	}
}

func TestBinanceEquityLatestMetadataAliasesActualTrade(t *testing.T) {
	metadataCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fapi/v1/exchangeInfo" {
			metadataCalls++
			fmt.Fprint(w, equityMetadata)
			return
		}
		if r.URL.Path != "/fapi/v1/aggTrades" || r.URL.Query().Get("symbol") != "QQQUSDT" || r.URL.Query().Get("limit") != "1" {
			t.Errorf("unexpected request %s", r.URL)
		}
		fmt.Fprint(w, `[{"p":"643.21","T":1792159202123}]`)
	}))
	defer srv.Close()
	p := NewBinanceEquity(srv.URL, srv.Client())
	for _, symbol := range []string{"QQQ", "QQQUSDT"} {
		q, err := p.Latest(context.Background(), symbol)
		if err != nil || q.Market != "alpaca" || q.Symbol != symbol || q.Feed != "binance-equity-perp-last" || q.Price != 643.21 || q.Time.UnixMilli() != 1792159202123 {
			t.Fatalf("quote=%+v error=%v", q, err)
		}
	}
	if metadataCalls != 1 {
		t.Fatalf("metadata requests=%d", metadataCalls)
	}
}

var _ Feed = (*BinanceEquity)(nil)

func TestEquityRefreshWaiterCancellation(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	client := &http.Client{Transport: marketTransport(func(r *http.Request) (*http.Response, error) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
		return publicResponse(http.StatusOK, equityMetadata)
	})}
	api := NewBinanceEquity("https://example.invalid", client)
	done := make(chan error, 1)
	go func() {
		_, err := api.resolve(t.Context(), "QQQ")
		done <- err
	}()
	<-started
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	waiting := make(chan error, 1)
	go func() {
		_, err := api.resolve(ctx, "QQQ")
		waiting <- err
	}()
	select {
	case err := <-waiting:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("waiting lookup returned %v", err)
		}
	case <-time.After(time.Second):
		t.Error("canceled lookup blocked behind another caller's exchangeInfo request")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if pair, err := api.resolve(t.Context(), "QQQ"); err != nil || pair != "QQQUSDT" || calls.Load() != 1 {
		t.Fatal("waiting lookup interrupted the owner's refresh")
	}
}

func TestBinanceEquityMalformedTrades(t *testing.T) {
	for _, body := range []string{`[]`, `{}`, `[{"p":"NaN","T":1792159202123}]`, `[{"p":"+Inf","T":1792159202123}]`, `[{"p":"0","T":1792159202123}]`, `[{"p":"-1","T":1792159202123}]`, `[{"p":"1","T":0}]`, `[{"p":"1","T":-1}]`, `[{"p":"1","T":999999999999999999}]`, `[{"p":"1"}]`, `[{"T":1792159202123}]`, `[{"p":1,"T":1792159202123}]`, `[{"p":"1","T":1792159202123},{"p":"2","T":1792159202124}]`, `[{"p":"1","T":1792159202123}] trailing`} {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/fapi/v1/exchangeInfo" {
					fmt.Fprint(w, equityMetadata)
					return
				}
				fmt.Fprint(w, body)
			}))
			defer srv.Close()
			if q, err := NewBinanceEquity(srv.URL, srv.Client()).Latest(context.Background(), "QQQ"); err == nil {
				t.Fatalf("accepted %+v", q)
			}
		})
	}
}

func TestBinanceEquityAnchorClosedBoundary(t *testing.T) {
	end := time.Date(2026, 10, 16, 14, 1, 0, 0, time.UTC).Add(-time.Millisecond)
	for _, tc := range []struct {
		name      string
		target    time.Time
		tolerance time.Duration
		price     float64
		missing   bool
	}{
		{"exact", end, 0, 100, false}, {"before", end.Add(-time.Millisecond), time.Minute, 90, false}, {"tolerance inclusive", end.Add(time.Second), time.Second, 100, false}, {"outside", end.Add(-time.Millisecond), time.Second, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/fapi/v1/exchangeInfo" {
					fmt.Fprint(w, equityMetadata)
					return
				}
				v := r.URL.Query()
				if r.URL.Path != "/fapi/v1/klines" || v.Get("symbol") != "QQQUSDT" || v.Get("interval") != "1m" || v.Get("limit") != "2" || v.Get("endTime") != fmt.Sprint(tc.target.UnixMilli()) {
					t.Errorf("wrong reference request %s", r.URL)
				}
				fmt.Fprintf(w, `[[%d,"90","95","85","90","1",%d],[%d,"95","110","90","100","1",%d]]`, end.Add(-2*time.Minute+time.Millisecond).UnixMilli(), end.Add(-time.Minute).UnixMilli(), end.Add(-time.Minute+time.Millisecond).UnixMilli(), end.UnixMilli())
			}))
			defer srv.Close()
			q, err := NewBinanceEquity(srv.URL, srv.Client()).Anchor(context.Background(), "QQQUSDT", tc.target, tc.tolerance)
			if tc.missing {
				if !errors.Is(err, ErrNoHistory) {
					t.Fatalf("want no history got %v", err)
				}
				return
			}
			if err != nil || q.Price != tc.price || q.Time.After(tc.target) || tc.target.Sub(q.Time) > tc.tolerance || q.Market != "alpaca" || q.Feed != "binance-equity-perp-last" || q.Symbol != "QQQUSDT" {
				t.Fatalf("quote=%+v err=%v", q, err)
			}
		})
	}
}

func TestBinanceEquityMetadataBoundsAndRecovery(t *testing.T) {
	large := strings.TrimSuffix(equityMetadata, "}") + `,"padding":"` + strings.Repeat("x", (1<<20)+100) + `"}`
	var raw struct{ Symbols []json.RawMessage }
	_ = json.Unmarshal([]byte(equityMetadata), &raw)
	many := `{"symbols":[` + strings.Repeat(string(raw.Symbols[0])+",", 1000) + string(raw.Symbols[0]) + `]}`
	for _, tc := range []struct {
		name, body string
		ok         bool
	}{
		{"actual metadata exceeds old one MiB", large, true}, {"missing required metadata", `{"symbols":[{"symbol":"QQQUSDT","baseAsset":"QQQ"}]}`, false},
		{"over four MiB", strings.Repeat(" ", 4<<20) + equityMetadata, false}, {"over thousand symbols", many, false}, {"malformed", `{"symbols":`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/fapi/v1/exchangeInfo" {
					if calls.Add(1) == 1 {
						fmt.Fprint(w, tc.body)
					} else {
						fmt.Fprint(w, equityMetadata)
					}
					return
				}
				fmt.Fprint(w, `[{"p":"1","T":1792159202123}]`)
			}))
			defer srv.Close()
			p := NewBinanceEquity(srv.URL, srv.Client())
			_, err := p.Latest(context.Background(), "QQQ")
			if (err == nil) != tc.ok {
				t.Fatalf("first error=%v wantOK=%v", err, tc.ok)
			}
			if _, err := p.Latest(context.Background(), "QQQ"); err != nil {
				t.Fatalf("did not recover %v", err)
			}
			want := int32(2)
			if tc.ok {
				want = 1
			}
			if calls.Load() != want {
				t.Fatalf("metadata calls %d want %d", calls.Load(), want)
			}
		})
	}
}

func TestBinanceEquityCacheRefreshFailureNotExtended(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fapi/v1/exchangeInfo" {
			if calls.Add(1) == 2 {
				http.Error(w, "PRIVATE_BODY", 503)
			} else {
				fmt.Fprint(w, equityMetadata)
			}
			return
		}
		fmt.Fprint(w, `[{"p":"1","T":1792159202123}]`)
	}))
	defer srv.Close()
	p := NewBinanceEquity(srv.URL, srv.Client())
	if _, err := p.Latest(context.Background(), "QQQ"); err != nil {
		t.Fatal(err)
	}
	published := *p.published.Load()
	if d := time.Until(published.expires); d > 5*time.Minute || d < 4*time.Minute {
		t.Fatalf("cache ttl %s", d)
	}
	published.expires = time.Now().Add(-time.Second)
	p.published.Store(&published)
	expired := published.expires
	if _, err := p.Latest(context.Background(), "QQQ"); err == nil || strings.Contains(err.Error(), "PRIVATE_BODY") {
		t.Fatalf("refresh error %v", err)
	}
	if !p.published.Load().expires.Equal(expired) {
		t.Fatal("failure extended cache")
	}
	if _, err := p.Latest(context.Background(), "QQQ"); err != nil {
		t.Fatal("recovery", err)
	}
	if _, err := p.Latest(context.Background(), "BTCUSDT"); err == nil {
		t.Fatal("invented crypto pair")
	}
	if _, err := p.Latest(context.Background(), "MISSING"); err == nil {
		t.Fatal("invented stock pair")
	}
	var wg sync.WaitGroup
	for i := 0; i < 20; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := p.Latest(context.Background(), "QQQ"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if calls.Load() != 3 {
		t.Fatalf("cache calls %d", calls.Load())
	}
}

func TestBinanceEquityAnchorRejectsMalformedBars(t *testing.T) {
	valid := `[[1792159200000,"95","110","90","100","1",1792159259999]]`
	bodies := []string{`[]`, `[[1]]`, strings.Replace(valid, "1792159200000", "1792159200001", 1), strings.Replace(valid, "1792159259999", "1792159260000", 1), strings.Replace(valid, `"100"`, `"NaN"`, 1), strings.Replace(valid, `"100"`, `"0"`, 1), strings.Replace(valid, `"110"`, `"NaN"`, 1), strings.Replace(valid, `"90"`, `"101"`, 1)}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/fapi/v1/exchangeInfo" {
					fmt.Fprint(w, equityMetadata)
					return
				}
				fmt.Fprint(w, body)
			}))
			defer srv.Close()
			_, err := NewBinanceEquity(srv.URL, srv.Client()).Anchor(context.Background(), "QQQ", time.UnixMilli(1792159260000), time.Minute)
			if body == "[]" {
				if !errors.Is(err, ErrNoHistory) {
					t.Fatal(err)
				}
			} else if err == nil || errors.Is(err, ErrNoHistory) {
				t.Fatalf("malformed bar misclassified %v", err)
			}
		})
	}
}

func TestBinanceEquityTransportBoundaries(t *testing.T) {
	for _, stage := range []string{"/fapi/v1/exchangeInfo", "/fapi/v1/aggTrades", "/fapi/v1/klines"} {
		for _, kind := range []string{"redirect", "timeout", "rate limit", "body limit", "malformed"} {
			t.Run(stage+kind, func(t *testing.T) {
				var hits atomic.Int32
				var requests atomic.Int32
				sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
				defer sink.Close()
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path != stage {
						fmt.Fprint(w, equityMetadata)
						return
					}
					requests.Add(1)
					switch kind {
					case "redirect":
						http.Redirect(w, r, sink.URL+"/PRIVATE_SECRET", 302)
					case "timeout":
						<-r.Context().Done()
					case "rate limit":
						http.Error(w, "PRIVATE_SECRET", 429)
					case "body limit":
						fmt.Fprint(w, strings.Repeat("x", (4<<20)+1))
					default:
						fmt.Fprint(w, `{"PRIVATE_SECRET":`)
					}
				}))
				defer srv.Close()
				client := srv.Client()
				client.Timeout = 2 * time.Second
				p := NewBinanceEquity(srv.URL, client)
				// Prime metadata for downstream timeout cases: only the selected
				// stage should consume the deadline, even under race instrumentation.
				if kind == "timeout" && stage != "/fapi/v1/exchangeInfo" {
					if _, err := p.resolve(context.Background(), "QQQ"); err != nil {
						t.Fatal(err)
					}
				}
				deadline := 2 * time.Second
				if kind == "timeout" {
					deadline = 200 * time.Millisecond
				}
				ctx, cancel := context.WithTimeout(context.Background(), deadline)
				defer cancel()
				start := time.Now()
				var err error
				if stage == "/fapi/v1/klines" {
					_, err = p.Anchor(ctx, "QQQ", time.UnixMilli(1792159260000), time.Minute)
				} else {
					_, err = p.Latest(ctx, "QQQ")
				}
				if err == nil || strings.Contains(err.Error(), "PRIVATE_SECRET") || strings.Contains(err.Error(), srv.URL) || hits.Load() != 0 || requests.Load() != 1 || time.Since(start) > time.Second {
					t.Fatalf("unsafe request err=%v redirects=%d requests=%d elapsed=%s", err, hits.Load(), requests.Load(), time.Since(start))
				}
			})
		}
	}
	p := NewBinanceEquity("https://example.invalid", nil)
	if p.client.Timeout != requestTimeout {
		t.Fatalf("timeout %s", p.client.Timeout)
	}
}

func TestBinanceEquityInvalidAnchorNoNetwork(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer srv.Close()
	p := NewBinanceEquity(srv.URL, srv.Client())
	for _, tc := range []struct {
		target    time.Time
		tolerance time.Duration
	}{{time.Time{}, time.Minute}, {time.Now(), -time.Second}, {time.UnixMilli(-1), 0}} {
		if _, err := p.Anchor(context.Background(), "QQQ", tc.target, tc.tolerance); err == nil {
			t.Fatal("accepted invalid range")
		}
	}
	if calls.Load() != 0 {
		t.Fatal("invalid anchor requested network")
	}
}

// Opt-in only: public read-only requests; no API keys, orders, configuration, or webhooks.
func TestBinanceEquityLiveReadOnly(t *testing.T) {
	if os.Getenv("MARKETWATCH_BINANCE_EQUITY_LIVE") != "1" {
		t.Skip("set MARKETWATCH_BINANCE_EQUITY_LIVE=1 for public Binance verification")
	}
	p := NewBinanceEquity("https://fapi.binance.com", nil)
	for _, symbol := range []string{"QQQ", "QQQUSDT", "AAPL", "AAPLUSDT"} {
		ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
		q, err := p.Latest(ctx, symbol)
		if err != nil {
			cancel()
			t.Fatal(symbol, err)
		}
		now := time.Now().UTC()
		age := now.Sub(q.Time)
		if age < -time.Second || age > 2*time.Minute || q.Symbol != symbol || q.Market != "alpaca" || q.Feed != "binance-equity-perp-last" || !validPrice(q.Price) {
			cancel()
			t.Fatalf("not fresh actual trade %+v age=%s", q, age)
		}
		target := now.Add(-time.Hour)
		a, err := p.Anchor(ctx, symbol, target, 2*time.Minute)
		cancel()
		if err != nil || a.Time.After(target) || target.Sub(a.Time) > 2*time.Minute || !validPrice(a.Price) || a.Symbol != symbol || a.Feed != q.Feed {
			t.Fatalf("invalid live anchor %+v error=%v", a, err)
		}
		t.Logf("LIVE %s tradePrice=%g tradeTime=%s age=%s anchorPrice=%g anchorTime=%s target=%s", symbol, q.Price, q.Time.Format(time.RFC3339Nano), age, a.Price, a.Time.Format(time.RFC3339Nano), target.Format(time.RFC3339Nano))
	}
}

func TestBinanceEquityRejectsNonEquityMetadata(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"crypto", `"underlyingType":"EQUITY"`, `"underlyingType":"COIN"`},
		{"commodity", `"underlyingType":"EQUITY"`, `"underlyingType":"COMMODITY"`},
		{"preIPO", `"contractType":"TRADIFI_PERPETUAL"`, `"contractType":"PERPETUAL"`},
		{"halted", `"status":"TRADING"`, `"status":"PENDING_TRADING"`},
		{"wrong quote", `"quoteAsset":"USDT"`, `"quoteAsset":"USDC"`},
		{"wrong margin", `"marginAsset":"USDT"`, `"marginAsset":"USDC"`},
		{"wrong pair", `"pair":"QQQUSDT"`, `"pair":"BTCUSDT"`},
		{"wrong base", `"baseAsset":"QQQ"`, `"baseAsset":"AAPL"`},
		{"missing tradfi", `["TradFi"]`, `["PreMarket"]`},
		{"missing fields", equityMetadata, `{"symbols":[{"symbol":"QQQUSDT","baseAsset":"QQQ"}]}`},
		{"null", equityMetadata, `{"symbols":null}`},
		{"duplicates", equityMetadata, strings.Replace(equityMetadata, "]}", ","+strings.TrimSuffix(strings.TrimPrefix(equityMetadata, `{"symbols":[`), "]}")+"]}", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tradeCalls int
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/fapi/v1/exchangeInfo" {
					fmt.Fprint(w, strings.ReplaceAll(equityMetadata, tc.from, tc.to))
					return
				}
				tradeCalls++
				fmt.Fprint(w, `[{"p":"1","T":1792159202123}]`)
			}))
			defer srv.Close()
			if q, err := NewBinanceEquity(srv.URL, srv.Client()).Latest(context.Background(), "QQQ"); err == nil || tradeCalls != 0 {
				t.Fatalf("accepted metadata q=%+v err=%v trades=%d", q, err, tradeCalls)
			}
		})
	}
}

func TestBinanceEquityRejectsMalformedSymbolWithoutNetwork(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls++; fmt.Fprint(w, equityMetadata) }))
	defer srv.Close()
	p := NewBinanceEquity(srv.URL, srv.Client())
	for _, s := range []string{"", "../QQQ", "QQQ?key=SECRET", strings.Repeat("Q", 33), "QQQ/USDT"} {
		if _, err := p.Latest(context.Background(), s); err == nil {
			t.Fatal("accepted", s)
		}
	}
	if calls != 0 {
		t.Fatalf("malformed inputs made %d requests", calls)
	}
}
