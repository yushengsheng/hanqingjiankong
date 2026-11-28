package extreme

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

const catalogFixture = `{"timezone":"UTC","symbols":[
 {"symbol":"币安人生USDC","baseAsset":"币安人生","quoteAsset":"USDC","status":"TRADING","isSpotTradingAllowed":true},
 {"symbol":"ETHUSDT","baseAsset":"ETH","quoteAsset":"USDT","status":"TRADING","isSpotTradingAllowed":true},
 {"symbol":"ETHBTC","baseAsset":"ETH","quoteAsset":"BTC","status":"TRADING","isSpotTradingAllowed":true},
 {"symbol":"BNBUSD","baseAsset":"BNB","quoteAsset":"USD","status":"TRADING","isSpotTradingAllowed":true},
 {"symbol":"HALTBTC","baseAsset":"HALT","quoteAsset":"BTC","status":"HALT","isSpotTradingAllowed":true},
 {"symbol":"NOTSPOTUSDT","baseAsset":"NOTSPOT","quoteAsset":"USDT","status":"TRADING","isSpotTradingAllowed":false}],"serverTime":1}`

type spotHTTPTransport func(*http.Request) (*http.Response, error)

func (transport spotHTTPTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func localSpotClient(t *testing.T, handler http.HandlerFunc) *http.Client {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	base, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: spotHTTPTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method != "GET" || req.URL.Scheme != "https" || req.URL.Host != "data-api.binance.vision" || req.URL.Path != "/api/v3/exchangeInfo" || req.URL.Query().Get("permissions") != "SPOT" || req.URL.Query().Get("showPermissionSets") != "false" || req.Header.Get("Authorization") != "" || req.Header.Get("X-MBX-APIKEY") != "" {
			return nil, fmt.Errorf("unexpected metadata request: %s %s", req.Method, req.URL)
		}
		req = req.Clone(req.Context())
		req.URL.Scheme, req.URL.Host = base.Scheme, base.Host
		return srv.Client().Transport.RoundTrip(req)
	})}
}

func spotItemSymbols(items []SpotDirectoryItem) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, item.Symbol)
	}
	return out
}

func TestSpotDirectoryListsActiveSpotPairsAcrossQuoteAssets(t *testing.T) {
	d := NewSpotDirectory(localSpotClient(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprint(w, catalogFixture)
	}))
	if err := d.refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	p := d.List("", 0, 2)
	if p.Total != 4 || !reflect.DeepEqual(spotItemSymbols(p.Items), []string{"BNBUSD", "ETHBTC"}) || p.CatalogAt == "" || p.CatalogGeneration != 1 {
		t.Fatalf("incorrect full catalog first page: %+v", p)
	}
	p = d.List("", 2, 2)
	if p.Total != 4 || !reflect.DeepEqual(spotItemSymbols(p.Items), []string{"ETHUSDT", "币安人生USDC"}) {
		t.Fatalf("non-global ordering or dropped literal: %+v", p)
	}
	row := p.Items[1]
	if row.BaseAsset != "币安人生" || row.QuoteAsset != "USDC" || row.State != "unavailable" || row.Price != 0 || row.QuoteTime != "" {
		t.Fatalf("invalid price-less literal: %+v", row)
	}
	if p = d.List("  eth ", 1, 5); p.Total != 2 || !reflect.DeepEqual(spotItemSymbols(p.Items), []string{"ETHUSDT"}) {
		t.Fatalf("incorrect filtered page: %+v", p)
	}
	if p = d.List("币安人生", 0, 50); p.Total != 1 || p.Items[0].Symbol != "币安人生USDC" {
		t.Fatalf("Unicode search failed: %+v", p)
	}
	if p = d.List(strings.Repeat("x", 128), 100000, 50); p.Total != 0 || p.Items == nil || len(p.Items) != 0 {
		t.Fatalf("incorrect empty result: %+v", p)
	}
}

func TestSpotDirectoryRetainsLastSuccessOnRefreshFailure(t *testing.T) {
	responses := make(chan string, 1)
	d := NewSpotDirectory(localSpotClient(t, func(w http.ResponseWriter, _ *http.Request) {
		if body := <-responses; body != "" {
			_, _ = fmt.Fprint(w, body)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = fmt.Fprint(w, "untrusted upstream response")
		}
	}))
	if first := d.List("", 0, 50); first.Total != 0 || first.CatalogAt != "" || first.CatalogGeneration != 0 || first.Items == nil {
		t.Fatalf("incorrect never-loaded catalog: %+v", first)
	}
	responses <- catalogFixture
	if err := d.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	initial := d.List("", 0, 50)
	for _, body := range []string{"", `{"symbols":[]}`, `{"symbols":[{"symbol":"ETHBTC","baseAsset":"ETH","quoteAsset":"BTC","status":"TRADING"}]}`, strings.Replace(catalogFixture, `"ETHUSDT"`, `"ETHBTC"`, 1), catalogFixture + `null`} {
		responses <- body
		if err := d.refresh(t.Context()); err == nil {
			t.Fatal("bad metadata unexpectedly succeeded")
		}
		got := d.List("", 0, 50)
		if got.CatalogError == "" || strings.Contains(got.CatalogError, "untrusted") || !reflect.DeepEqual(got.Items, initial.Items) || got.CatalogAt != initial.CatalogAt || got.CatalogGeneration != initial.CatalogGeneration {
			t.Fatalf("failure altered last successful catalog or lost sanitized status: %+v", got)
		}
	}
	responses <- strings.ReplaceAll(catalogFixture, `"ETHBTC","baseAsset":"ETH","quoteAsset":"BTC","status":"TRADING"`, `"ETHBTC","baseAsset":"ETH","quoteAsset":"BTC","status":"HALT"`)
	if err := d.refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := d.List("", 0, 50); got.CatalogError != "" || got.Total != 3 || got.CatalogGeneration != 2 || got.CatalogAt == "" {
		t.Fatalf("new successful catalog failed to replace removed pair: %+v", got)
	}
}

func TestSpotDirectoryRejectsAmbiguousMetadataWithoutChangingCatalog(t *testing.T) {
	const validRow = `{"symbol":"ETHBTC","baseAsset":"ETH","quoteAsset":"BTC","status":"TRADING","isSpotTradingAllowed":true}`
	const validArray = `[` + validRow + `]`
	const validDoc = `{"symbols":` + validArray + `}`
	for _, tc := range []struct{ name, body string }{
		{"duplicate symbols arrays", `{"symbols":[],"symbols":` + validArray + `}`},
		{"escaped duplicate symbols", `{"symbols":[],"symb\u006fls":` + validArray + `}`},
		{"case shadow symbols", `{"symbols":[],"Symbols":` + validArray + `}`},
		{"case-only symbols", `{"Symbols":` + validArray + `}`},
		{"wrong root kind", `[` + validDoc + `]`},
		{"duplicate quote", strings.Replace(validDoc, `"quoteAsset":"BTC"`, `"quoteAsset":"BTC","quoteAsset":"USDT"`, 1)},
		{"escaped duplicate base", strings.Replace(validDoc, `"baseAsset":"ETH"`, `"baseAsset":"Other","base\u0041sset":"ETH"`, 1)},
		{"same duplicate symbol", strings.Replace(validDoc, `"symbol":"ETHBTC"`, `"symbol":"ETHBTC","symbol":"ETHBTC"`, 1)},
		{"status shadow", strings.Replace(validDoc, `"status":"TRADING"`, `"status":"HALT","STATUS":"TRADING"`, 1)},
		{"allowed shadow", strings.Replace(validDoc, `"isSpotTradingAllowed":true`, `"isSpotTradingAllowed":false,"ISSPOTTRADINGALLOWED":true`, 1)},
		{"case-only quote", strings.Replace(validDoc, `"quoteAsset"`, `"QuoteAsset"`, 1)},
		{"null status", strings.Replace(validDoc, `"status":"TRADING"`, `"status":null`, 1)},
		{"null allowed", strings.Replace(validDoc, `:true`, `:null`, 1)},
		{"wrong allowed type", strings.Replace(validDoc, `:true`, `:"true"`, 1)},
		{"malformed inactive row", strings.Replace(validDoc, `]`, `,{"symbol":"HALTBTC","baseAsset":"HALT","quoteAsset":42,"status":"HALT","isSpotTradingAllowed":true}]`, 1)},
		{"unknown status with valid row", strings.Replace(validDoc, `]`, `,{"symbol":"HALTBTC","baseAsset":"HALT","quoteAsset":"BTC","status":" TRADING","isSpotTradingAllowed":true}]`, 1)},
		{"invalid surrogate in skipped value", strings.Replace(validDoc, `"symbols":`, `"ignored":"\ud800","symbols":`, 1)},
		{"trailing document", validDoc + `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			responses := make(chan string, 1)
			d := NewSpotDirectory(localSpotClient(t, func(w http.ResponseWriter, _ *http.Request) {
				_, _ = fmt.Fprint(w, <-responses)
			}))
			responses <- catalogFixture
			if err := d.refresh(t.Context()); err != nil {
				t.Fatal(err)
			}
			d.setConnected(true)
			now := time.Now()
			d.ingest([]rawTickerItem{spotTicker("1dTicker", "ETHBTC", "0.02", now)}, now)
			before := d.List("", 0, 50)
			responses <- tc.body
			if err := d.refresh(t.Context()); err == nil {
				t.Fatalf("ambiguous/malformed metadata was accepted: %+v", d.List("", 0, 50))
			}
			after := d.List("", 0, 50)
			if after.CatalogError == "" {
				t.Fatal("missing catalog failure status")
			}
			after.CatalogError = ""
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("malformed metadata replaced confirmed catalog/quote: before=%+v after=%+v", before, after)
			}
		})
	}
}

func TestSpotExchangeInfoSkipsLargeUnrelatedNestedFieldsWithoutCopying(t *testing.T) {
	// Both fixtures are constructed before measurement, under the HTTP cap.
	// The wide object also catches bookkeeping for irrelevant nested keys.
	fixture := func(width int) []byte {
		var nested strings.Builder
		nested.WriteString(`{"permissionSets":[{"prefix":"`)
		nested.WriteString(strings.Repeat("X", width*96))
		nested.WriteByte('"')
		for i := range width {
			fmt.Fprintf(&nested, `,"ignored%d":[{"status":"HALT","quoteAsset":"WRONG"}]`, i)
		}
		nested.WriteString(`}],`)
		return []byte(strings.Replace(catalogFixture, `{"symbol":"币安人生USDC"`, nested.String()+`"symbol":"币安人生USDC"`, 1))
	}
	small, large := fixture(1), fixture(50_000)
	measure := func(body []byte) uint64 {
		t.Helper()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		pairs, err := decodeSpotExchangeInfo(body)
		runtime.ReadMemStats(&after)
		literal := spotPair{Symbol: "币安人生USDC", BaseAsset: "币安人生", QuoteAsset: "USDC"}
		if err != nil || len(pairs) != 4 || pairs[3] != literal {
			t.Fatalf("ignored fields altered an exact identity or eligibility: %+v (%v)", pairs, err)
		}
		return after.TotalAlloc - before.TotalAlloc
	}
	base, wide := measure(small), measure(large)
	t.Logf("decoder allocated %d bytes for small fixture, %d for large (%d-byte document)", base, wide, len(large))
	if wide > base+(1<<20) {
		t.Fatalf("skipped fields caused %d extra allocated bytes", wide-base)
	}
}

func TestSpotMetadataBacksOffThroughBinanceRateLimitDeadline(t *testing.T) {
	const retrySeconds = "7200"
	base := time.Now().UTC().Truncate(time.Second)
	for _, tc := range []struct {
		status int
		retry  string
		want   time.Duration
	}{
		{429, retrySeconds, 2 * time.Hour},
		{418, base.Add(3 * time.Hour).Format(http.TimeFormat), 3 * time.Hour},
		{429, "15", time.Hour},
		{429, "invalid retry value", time.Hour},
		{503, retrySeconds, time.Hour},
	} {
		d := NewSpotDirectory(localSpotClient(t, func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Retry-After", tc.retry)
			w.WriteHeader(tc.status)
		}))
		err := d.refresh(t.Context())
		if err == nil || spotRefreshDelay(err, base) != tc.want || strings.Contains(d.List("", 0, 50).CatalogError, tc.retry) {
			t.Fatalf("HTTP %d got delay %v and error %v", tc.status, spotRefreshDelay(err, base), err)
		}
	}
}
