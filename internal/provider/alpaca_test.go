package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func alpacaServer(t *testing.T, clock string, data http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("APCA-API-KEY-ID") != "test-key" || r.Header.Get("APCA-API-SECRET-KEY") != "test-secret" {
			t.Error("missing Alpaca authentication")
		}
		if r.URL.Path == "/v2/clock" {
			if clock == "" {
				_, _ = fmt.Fprintf(w, `{"is_open":true,"timestamp":%q}`, time.Now().UTC().Format(time.RFC3339Nano))
			} else {
				_, _ = w.Write([]byte(clock))
			}
			return
		}
		data(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestAlpacaClockFailsClosed(t *testing.T) {
	cases := []struct {
		name, clock string
		closed      bool
	}{
		{"closed", fmt.Sprintf(`{"is_open":false,"timestamp":%q}`, time.Now().UTC().Format(time.RFC3339Nano)), true},
		{"missing timestamp", `{"is_open":true}`, false},
		{"missing flag", fmt.Sprintf(`{"timestamp":%q}`, time.Now().UTC().Format(time.RFC3339Nano)), false},
		{"stale", fmt.Sprintf(`{"is_open":true,"timestamp":%q}`, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)), false},
		{"future", fmt.Sprintf(`{"is_open":true,"timestamp":%q}`, time.Now().Add(time.Minute).UTC().Format(time.RFC3339Nano)), false},
		{"null flag", fmt.Sprintf(`{"is_open":null,"timestamp":%q}`, time.Now().UTC().Format(time.RFC3339Nano)), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var dataHits atomic.Int32
			server := alpacaServer(t, tc.clock, func(w http.ResponseWriter, r *http.Request) {
				dataHits.Add(1)
				_, _ = w.Write([]byte(`{"trades":{"AAPL":{"p":1,"t":"2026-10-16T14:00:00Z"}}}`))
			})
			_, err := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "iex", server.Client()).Latest(context.Background(), "AAPL")
			if err == nil || errors.Is(err, ErrMarketClosed) != tc.closed || dataHits.Load() != 0 {
				t.Fatalf("clock did not fail closed: %v dataHits=%d", err, dataHits.Load())
			}
		})
	}
}

func TestAlpacaClockWaitHonorsCallerContext(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	var clockCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/clock" {
			if clockCalls.Add(1) == 1 {
				close(entered)
				<-release
			} else {
				<-r.Context().Done()
				return
			}
			_, _ = fmt.Fprintf(w, `{"is_open":true,"timestamp":%q}`, time.Now().UTC().Format(time.RFC3339Nano))
			return
		}
		_, _ = w.Write([]byte(`{"trades":{"AAPL":{"p":1,"t":"2026-10-16T14:00:00Z"}}}`))
	}))
	defer server.Close()
	p := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "iex", server.Client())
	first := make(chan error, 1)
	go func() { _, err := p.Latest(context.Background(), "AAPL"); first <- err }()
	<-entered
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() { _, err := p.Latest(ctx, "AAPL"); second <- err }()
	select {
	case err := <-second:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("lost context: %v", err)
		}
	case <-time.After(200 * time.Millisecond):
		t.Error("waiting for shared clock ignored context deadline")
	}
	close(release)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
}

func TestAlpacaClockIsBrieflyCached(t *testing.T) {
	var clocks atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v2/clock" {
			clocks.Add(1)
			_, _ = fmt.Fprintf(w, `{"is_open":true,"timestamp":%q}`, time.Now().UTC().Format(time.RFC3339Nano))
			return
		}
		_, _ = w.Write([]byte(`{"trades":{"AAPL":{"p":1,"t":"2026-10-16T14:00:00Z"}}}`))
	}))
	defer server.Close()
	p := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "iex", server.Client())
	for i := 0; i < 2; i++ {
		if _, err := p.Latest(context.Background(), "AAPL"); err != nil {
			t.Fatal(err)
		}
	}
	if clocks.Load() != 1 {
		t.Fatalf("clock requests=%d, want 1", clocks.Load())
	}
	time.Sleep(1100 * time.Millisecond)
	if _, err := p.Latest(context.Background(), "AAPL"); err != nil {
		t.Fatal(err)
	}
	if clocks.Load() != 2 {
		t.Fatalf("stale clock cache not refreshed: %d", clocks.Load())
	}
}

func TestAlpacaAnchorUsesSplitAdjustedClosedBarAcrossPages(t *testing.T) {
	target := time.Date(2026, 10, 16, 14, 1, 0, 0, time.UTC)
	for _, tc := range []struct {
		name      string
		target    time.Time
		price     float64
		timestamp time.Time
	}{
		{"exact boundary", target, 101, target},
		{"before boundary", target.Add(-time.Nanosecond), 99, target.Add(-time.Minute)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hits := 0
			server := alpacaServer(t, "", func(w http.ResponseWriter, r *http.Request) {
				hits++
				q := r.URL.Query()
				start, err := time.Parse(time.RFC3339Nano, q.Get("start"))
				end, endErr := time.Parse(time.RFC3339Nano, q.Get("end"))
				if r.URL.Path != "/v2/stocks/AAPL/bars" || q.Get("timeframe") != "1Min" || q.Get("adjustment") != "split" || q.Get("sort") != "desc" || q.Get("feed") != "sip" || q.Get("limit") != "100" || err != nil || endErr != nil || !start.Equal(tc.target.Add(-2*time.Minute)) || !end.Equal(tc.target) {
					t.Errorf("unexpected bars request: %s", r.URL)
				}
				if hits == 1 {
					if q.Get("page_token") != "" {
						t.Error("unexpected initial token")
					}
					_, _ = w.Write([]byte(`{"bars":[{"t":"2026-10-16T14:01:00Z","c":999}],"next_page_token":"page+2/opaque"}`))
					return
				}
				if q.Get("page_token") != "page+2/opaque" {
					t.Error("token not preserved")
				}
				_, _ = w.Write([]byte(`{"bars":[{"t":"2026-10-16T14:00:00Z","c":101},{"t":"2026-10-16T13:59:00Z","c":99}],"next_page_token":null}`))
			})
			q, err := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "sip", server.Client()).Anchor(context.Background(), "AAPL", tc.target, time.Minute)
			if err != nil || q.Market != "alpaca" || q.Symbol != "AAPL" || q.Feed != "sip" || q.Price != tc.price || !q.Time.Equal(tc.timestamp) || hits != 2 {
				t.Fatalf("quote=%+v error=%v hits=%d", q, err, hits)
			}
		})
	}
}

func TestAlpacaAnchorPaginationIsBounded(t *testing.T) {
	for _, mode := range []string{"unique tokens", "repeated token", "oversized token", "oversized page"} {
		t.Run(mode, func(t *testing.T) {
			hits := 0
			server := alpacaServer(t, "", func(w http.ResponseWriter, r *http.Request) {
				hits++
				token := fmt.Sprint(hits)
				if mode == "repeated token" {
					token = "same"
				}
				if mode == "oversized token" {
					token = strings.Repeat("x", 4097)
				}
				bars := `[]`
				if mode == "oversized page" {
					bars = `[` + strings.Repeat(`{"t":"2026-10-16T14:01:00Z","c":1},`, 100) + `{"t":"2026-10-16T14:01:00Z","c":1}]`
				}
				if hits > 5 {
					t.Error("unbounded pagination")
					token = ""
				}
				_, _ = fmt.Fprintf(w, `{"bars":%s,"next_page_token":%q}`, bars, token)
			})
			_, err := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "iex", server.Client()).Anchor(context.Background(), "AAPL", time.Date(2026, 10, 16, 14, 1, 0, 0, time.UTC), time.Minute)
			wantHits := map[string]int{"unique tokens": 5, "repeated token": 2, "oversized token": 1, "oversized page": 1}[mode]
			if err == nil || hits != wantHits {
				t.Fatalf("pagination not bounded: hits=%d want=%d err=%v", hits, wantHits, err)
			}
		})
	}
}

func TestAlpacaRejectsMissingCredentialsBeforeHTTP(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		_, _ = fmt.Fprintf(w, `{"is_open":true,"timestamp":%q}`, time.Now().UTC().Format(time.RFC3339Nano))
	}))
	defer server.Close()
	for _, creds := range [][2]string{{"", ""}, {"key", ""}, {"", "secret"}} {
		p := NewAlpaca(server.URL, server.URL, creds[0], creds[1], "iex", server.Client())
		if _, err := p.Latest(context.Background(), "AAPL"); err == nil || !strings.Contains(err.Error(), "credentials") {
			t.Fatalf("missing credentials accepted: %v", err)
		}
		if _, err := p.Anchor(context.Background(), "AAPL", time.Now(), time.Minute); err == nil || !strings.Contains(err.Error(), "credentials") {
			t.Fatalf("missing anchor credentials accepted: %v", err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("made credentialless requests: %d", hits.Load())
	}
}

func TestAlpacaLatestRejectsMalformedOrMissingSymbol(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"trades":{}}`, `{"trades":{"MSFT":{"p":1,"t":"2026-10-16T14:00:00Z"}}}`,
		`{"trades":{"AAPL":{"p":0,"t":"2026-10-16T14:00:00Z"}}}`, `{"trades":{"AAPL":{"p":-1,"t":"2026-10-16T14:00:00Z"}}}`,
		`{"trades":{"AAPL":{"p":"1","t":"2026-10-16T14:00:00Z"}}}`, `{"trades":{"AAPL":{"p":1,"t":"bad"}}}`, `{"trades":{"AAPL":{"p":1}}}`,
		`{"trades":{"AAPL":{"p":1,"t":"1970-01-01T00:00:00Z"}}}`, `{"trades":{"AAPL":null}}`,
	} {
		t.Run(body, func(t *testing.T) {
			server := alpacaServer(t, "", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
			_, err := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "iex", server.Client()).Latest(context.Background(), "AAPL")
			if err == nil || strings.Contains(err.Error(), body) {
				t.Fatalf("invalid/unsafe trade error: %v", err)
			}
		})
	}
}

func TestAlpacaAnchorRejectsMalformedFields(t *testing.T) {
	for _, body := range []string{
		`{}`, `{"bars":"wrong"}`, `{"bars":[{}]}`, `{"bars":[{"t":"2026-10-16T14:00:00Z"}]}`,
		`{"bars":[{"t":"2026-10-16T14:00:00Z","c":0}]}`, `{"bars":[{"t":"2026-10-16T14:00:00Z","c":-1}]}`,
		`{"bars":[{"t":"2026-10-16T14:00:00Z","c":"NaN"}]}`, `{"bars":[{"t":"bad","c":1}]}`,
		`{"bars":[{"t":"2026-10-16T14:00:00.000000001Z","c":1}]}`,
		`{"bars":[],"next_page_token":false}`,
	} {
		t.Run(body, func(t *testing.T) {
			server := alpacaServer(t, "", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
			q, err := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "iex", server.Client()).Anchor(context.Background(), "AAPL", time.Date(2026, 10, 16, 14, 2, 0, 0, time.UTC), time.Minute)
			if err == nil || errors.Is(err, ErrNoHistory) {
				t.Fatalf("accepted/misclassified malformed bar: %+v %v", q, err)
			}
		})
	}
}

func TestAlpacaAnchorNoHistoryWithinTolerance(t *testing.T) {
	for _, body := range []string{`{"bars":[]}`, `{"bars":null}`, `{"bars":[{"t":"2026-10-16T14:01:00Z","c":1}]}`, `{"bars":[{"t":"2026-10-16T13:58:00Z","c":1}]}`} {
		server := alpacaServer(t, "", func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) })
		_, err := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "iex", server.Client()).Anchor(context.Background(), "AAPL", time.Date(2026, 10, 16, 14, 1, 0, 0, time.UTC), time.Minute)
		if !errors.Is(err, ErrNoHistory) {
			t.Fatalf("want no history for %s: %v", body, err)
		}
	}
}

func TestAlpacaHTTPErrorsNeverExposeCredentialsOrBodies(t *testing.T) {
	for _, endpoint := range []string{"clock", "latest", "anchor"} {
		for _, tc := range []struct {
			status int
			want   string
		}{{401, "authentication"}, {403, "permission"}, {429, "rate limit"}} {
			t.Run(fmt.Sprintf("%s/%d", endpoint, tc.status), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("APCA-API-KEY-ID") != "test-key" || r.Header.Get("APCA-API-SECRET-KEY") != "test-secret" {
						t.Error("missing authentication")
					}
					if r.URL.Path == "/v2/clock" && endpoint != "clock" {
						_, _ = fmt.Fprintf(w, `{"is_open":true,"timestamp":%q}`, time.Now().UTC().Format(time.RFC3339Nano))
						return
					}
					w.WriteHeader(tc.status)
					_, _ = w.Write([]byte("remote-sensitive-body test-key test-secret"))
				}))
				defer server.Close()
				p := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "iex", server.Client())
				var err error
				if endpoint == "anchor" {
					_, err = p.Anchor(context.Background(), "AAPL", time.Now(), time.Minute)
				} else {
					_, err = p.Latest(context.Background(), "AAPL")
				}
				if err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("unhelpful error: %v", err)
				}
				for _, secret := range []string{server.URL, "test-key", "test-secret", "remote-sensitive-body"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("external details leaked: %v", err)
					}
				}
			})
		}
	}
}

func TestAlpacaRedirectCannotLeakAuthentication(t *testing.T) {
	var hits atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	defer destination.Close()
	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer source.Close()
	_, err := NewAlpaca(source.URL, source.URL, "test-key", "test-secret", "iex", source.Client()).Latest(context.Background(), "AAPL")
	if err == nil || hits.Load() != 0 {
		t.Fatalf("followed authenticated redirect: %v hits=%d", err, hits.Load())
	}
}

func TestAlpacaLatestAuthenticatedClockAndActualTradeTime(t *testing.T) {
	tradeTime := time.Date(2026, 10, 16, 14, 0, 2, 123000000, time.UTC)
	server := alpacaServer(t, "", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/stocks/trades/latest" || r.URL.Query().Get("symbols") != "AAPL" || r.URL.Query().Get("feed") != "iex" {
			t.Errorf("unexpected latest request: %s", r.URL)
		}
		_, _ = w.Write([]byte(`{"trades":{"AAPL":{"p":245.5,"t":"2026-10-16T14:00:02.123Z"}}}`))
	})
	q, err := NewAlpaca(server.URL, server.URL, "test-key", "test-secret", "iex", server.Client()).Latest(context.Background(), "AAPL")
	if err != nil || q.Market != "alpaca" || q.Symbol != "AAPL" || q.Feed != "iex" || q.Price != 245.5 || !q.Time.Equal(tradeTime) {
		t.Fatalf("quote=%+v err=%v", q, err)
	}
}
