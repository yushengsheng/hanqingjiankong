package provider

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type yahooRoundTrip func(*http.Request) (*http.Response, error)

func (f yahooRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func yahooFixture(t *testing.T, handler http.HandlerFunc) *http.Client {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	target, _ := url.Parse(server.URL)
	transport := server.Client().Transport
	return &http.Client{Transport: yahooRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.Method != http.MethodGet || r.URL.Scheme != "https" || r.URL.Host != "query1.finance.yahoo.com" || r.URL.User != nil {
			t.Errorf("not fixed public HTTPS GET: %s", r.URL)
		}
		if r.Header.Get("User-Agent") != "Mozilla/5.0" {
			t.Errorf("missing public User-Agent")
		}
		for _, key := range []string{"Authorization", "Proxy-Authorization", "Apca-Api-Key-Id", "Apca-Api-Secret-Key", "Cookie"} {
			if r.Header.Get(key) != "" {
				t.Errorf("unexpected authentication header %s", key)
			}
		}
		copy := r.Clone(r.Context())
		u := *r.URL
		u.Scheme, u.Host = target.Scheme, target.Host
		copy.URL = &u
		return transport.RoundTrip(copy)
	})}
}

func yahooBody(symbol, currency string, price float64, timestamp int64) string {
	return fmt.Sprintf(`{"chart":{"result":[{"meta":{"symbol":%q,"currency":%q,"regularMarketPrice":%v,"regularMarketTime":%d,"marketState":"CLOSED"},"timestamp":[1],"indicators":{"quote":[{"close":[99999]}]}}],"error":null}}`, symbol, currency, price, timestamp)
}

func TestYahooObservationRejectsInvalidMetadataWithoutSyntheticFallback(t *testing.T) {
	stamp := time.Now().Add(-time.Hour).Unix()
	valid := yahooBody("QQQ", "USD", 612.75, stamp)
	cases := map[string]string{
		"wrong identity":                yahooBody("SPY", "USD", 612.75, stamp),
		"wrong currency":                yahooBody("QQQ", "EUR", 612.75, stamp),
		"missing currency":              yahooBody("QQQ", "", 612.75, stamp),
		"missing symbol":                yahooBody("", "USD", 612.75, stamp),
		"zero price":                    yahooBody("QQQ", "USD", 0, stamp),
		"negative price":                yahooBody("QQQ", "USD", -1, stamp),
		"missing price with valid bars": strings.Replace(valid, `"regularMarketPrice":612.75,`, "", 1),
		"null price":                    strings.Replace(valid, `"regularMarketPrice":612.75`, `"regularMarketPrice":null`, 1),
		"overflow price":                strings.Replace(valid, `"regularMarketPrice":612.75`, `"regularMarketPrice":1e999`, 1),
		"NaN":                           strings.Replace(valid, `"regularMarketPrice":612.75`, `"regularMarketPrice":"NaN"`, 1),
		"missing time":                  strings.Replace(valid, fmt.Sprintf(`"regularMarketTime":%d,`, stamp), "", 1),
		"epoch time":                    yahooBody("QQQ", "USD", 1, 0),
		"negative time":                 yahooBody("QQQ", "USD", 1, -1),
		"future time":                   yahooBody("QQQ", "USD", 1, time.Now().Add(time.Hour).Unix()),
		"chart error even with data":    strings.Replace(valid, `"error":null`, `"error":{"description":"sensitive-remote-body"}`, 1),
		"not found":                     `{"chart":{"result":null,"error":{"code":"Not Found","description":"sensitive-remote-body"}}}`,
		"missing result":                `{}`, "malformed": `{"sensitive-remote-body":`, "null result": `{"chart":{"result":[null]}}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			client := yahooFixture(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
			q, err := NewYahooObservation(client).Latest(context.Background(), "QQQ")
			if err == nil || q.Price != 0 || !q.Time.IsZero() {
				t.Fatalf("invalid quote accepted: %+v %v", q, err)
			}
			if strings.Contains(err.Error(), "sensitive-remote-body") || strings.Contains(err.Error(), "https://") {
				t.Fatalf("remote details leaked: %v", err)
			}
		})
	}
}

func TestYahooObservationAnchorAlwaysRefusesWithoutNetwork(t *testing.T) {
	p := NewYahooObservation(&http.Client{Transport: yahooRoundTrip(func(*http.Request) (*http.Response, error) { t.Fatal("Anchor attempted HTTP"); return nil, nil })})
	for _, symbol := range []string{"QQQ", "", "../bad"} {
		q, err := p.Anchor(context.Background(), symbol, time.Now(), time.Minute)
		if !errors.Is(err, ErrNoHistory) || q.Price != 0 || !q.Time.IsZero() {
			t.Fatalf("Anchor must refuse: %+v %v", q, err)
		}
	}
	if ErrCredentialsMissing == nil || !errors.Is(fmt.Errorf("wrapped: %w", ErrCredentialsMissing), ErrCredentialsMissing) {
		t.Fatal("missing credentials sentinel unavailable")
	}
}

func TestYahooObservationRejectsUnsafeSymbolsBeforeHTTP(t *testing.T) {
	var hits atomic.Int32
	p := NewYahooObservation(&http.Client{Transport: yahooRoundTrip(func(*http.Request) (*http.Response, error) {
		hits.Add(1)
		return nil, errors.New("network should not be reached")
	})})
	for _, symbol := range []string{"", "../QQQ", "QQQ?secret=value", "QQQ#fragment", "QQQ/other", "QQQ\n", strings.Repeat("A", 33)} {
		if _, err := p.Latest(context.Background(), symbol); err == nil {
			t.Errorf("accepted invalid symbol %q", symbol)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("invalid input reached network %d times", hits.Load())
	}
}

func TestYahooObservationClientIsBoundedAndCredentialFree(t *testing.T) {
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse("https://query1.finance.yahoo.com")
	jar.SetCookies(u, []*http.Cookie{{Name: "private-cookie", Value: "secret"}})
	original := yahooFixture(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, yahooBody("QQQ", "USD", 1, time.Now().Add(-time.Minute).Unix()))
	})
	original.Jar = jar
	p := NewYahooObservation(original)
	if p.client == original || p.client.Timeout <= 0 || p.client.Timeout > requestTimeout || p.client.Jar != nil {
		t.Errorf("unsafe client bounds or credential jar: timeout=%v jar=%v", p.client.Timeout, p.client.Jar != nil)
	}
	if original.Timeout != 0 || original.Jar != jar {
		t.Error("constructor mutated caller client")
	}
	if _, err := p.Latest(context.Background(), "QQQ"); err != nil {
		t.Fatal(err)
	}
	nilClient := NewYahooObservation(nil)
	if nilClient.client == nil || nilClient.client.Timeout <= 0 {
		t.Fatal("nil client not bounded")
	}
}

func TestYahooObservationRedirectNotFollowed(t *testing.T) {
	var hits atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer destination.Close()
	client := yahooFixture(t, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL+"/secret", http.StatusTemporaryRedirect)
	})
	_, err := NewYahooObservation(client).Latest(context.Background(), "QQQ")
	if err == nil || hits.Load() != 0 {
		t.Fatalf("redirect followed: hits=%d err=%v", hits.Load(), err)
	}
	if strings.Contains(err.Error(), destination.URL) {
		t.Fatal("redirect URL leaked")
	}
}

func TestYahooObservationHTTPErrorsAreSanitized(t *testing.T) {
	for _, status := range []int{401, 403, 404, 429, 500} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			client := yahooFixture(t, func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				fmt.Fprint(w, "sensitive-remote-body private-secret")
			})
			_, err := NewYahooObservation(client).Latest(context.Background(), "QQQ")
			if err == nil || !strings.Contains(err.Error(), fmt.Sprint(status)) {
				t.Fatalf("missing HTTP failure: %v", err)
			}
			for _, secret := range []string{"sensitive-remote-body", "private-secret", "query1.finance.yahoo.com"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("leaked details: %v", err)
				}
			}
		})
	}
	client := &http.Client{Transport: yahooRoundTrip(func(*http.Request) (*http.Response, error) {
		return nil, errors.New("https://secret-host/private-token")
	})}
	if _, err := NewYahooObservation(client).Latest(context.Background(), "QQQ"); err == nil || strings.Contains(err.Error(), "secret-host") {
		t.Fatalf("unsafe transport failure: %v", err)
	}
}

type yahooCountBody struct {
	reader io.Reader
	bytes  int
	closed bool
}

func (b *yahooCountBody) Read(p []byte) (int, error) {
	n, err := b.reader.Read(p)
	b.bytes += n
	return n, err
}
func (b *yahooCountBody) Close() error { b.closed = true; return nil }
func TestYahooObservationResponseBound(t *testing.T) {
	body := &yahooCountBody{reader: strings.NewReader(strings.Repeat(" ", maxResponseBytes+100))}
	client := &http.Client{Transport: yahooRoundTrip(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Body: body, Header: make(http.Header)}, nil
	})}
	if _, err := NewYahooObservation(client).Latest(context.Background(), "QQQ"); err == nil {
		t.Fatal("oversized response accepted")
	}
	if body.bytes > maxResponseBytes+1 || !body.closed {
		t.Fatalf("unbounded/leaked response: bytes=%d closed=%v", body.bytes, body.closed)
	}
}

func TestYahooObservationTimeout(t *testing.T) {
	client := yahooFixture(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := NewYahooObservation(client).Latest(ctx, "QQQ"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lost caller deadline: %v", err)
	}
	client.Timeout = 20 * time.Millisecond
	start := time.Now()
	if _, err := NewYahooObservation(client).Latest(context.Background(), "QQQ"); err == nil || time.Since(start) > time.Second {
		t.Fatalf("client timeout ignored: %v", err)
	}
}

// TestYahooObservationPublicQQQ is an opt-in, credential-free public network probe.
func TestYahooObservationPublicQQQ(t *testing.T) {
	if os.Getenv("MARKETWATCH_TEST_YAHOO_PUBLIC") != "1" {
		t.Skip("set MARKETWATCH_TEST_YAHOO_PUBLIC=1 for read-only public QQQ probe")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	q, err := NewYahooObservation(nil).Latest(ctx, "QQQ")
	if err != nil {
		t.Fatal(err)
	}
	if q.Market != "alpaca" || q.Symbol != "QQQ" || q.Feed != "yahoo-public" || !validPrice(q.Price) || !validTime(q.Time) || q.Time.After(time.Now()) {
		t.Fatalf("invalid public quote: %+v", q)
	}
	t.Logf("PUBLIC REFERENCE ONLY: market=%s symbol=%s feed=%s price=%v quote_time=%s checked_at=%s; possibly delayed/closed, not alert data", q.Market, q.Symbol, q.Feed, q.Price, q.Time.Format(time.RFC3339), time.Now().UTC().Format(time.RFC3339))
}

func TestYahooObservationLatestActualPublicLastTradeEvenClosed(t *testing.T) {
	stamp := time.Now().Add(-72 * time.Hour).Unix()
	client := yahooFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v8/finance/chart/qqq" || r.URL.Query().Get("range") != "1d" || r.URL.Query().Get("interval") != "1m" || len(r.URL.Query()) != 2 {
			t.Errorf("unexpected public chart request: %s", r.URL)
		}
		fmt.Fprint(w, yahooBody("QQQ", "USD", 612.75, stamp))
	})
	q, err := NewYahooObservation(client).Latest(context.Background(), "qqq")
	if err != nil || q.Market != "alpaca" || q.Symbol != "qqq" || q.Feed != "yahoo-public" || q.Price != 612.75 || !q.Time.Equal(time.Unix(stamp, 0)) || q.Time.Location() != time.UTC {
		t.Fatalf("quote=%+v err=%v", q, err)
	}
}
