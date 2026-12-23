package provider

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

type marketTransport func(*http.Request) (*http.Response, error)

func (f marketTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func publicResponse(status int, body string) (*http.Response, error) {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
}

const publicTicker = `{"symbol":"BTCUSDT","lastPrice":"10","priceChangePercent":"-1.5","highPrice":"12","lowPrice":"8","volume":"3","quoteVolume":"31.5"}`

func TestSpotMarketsBatchAndFilters(t *testing.T) {
	calls := 0
	client := &http.Client{Transport: marketTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Path != "/api/v3/ticker/24hr" || req.URL.RawQuery != "symbolStatus=TRADING" {
			t.Fatal("not using the spot trading list")
		}
		rows := []string{publicTicker, publicTicker, strings.Replace(publicTicker, "BTC", "测试", 1),
			strings.Replace(publicTicker, "BTCUSDT", "ETHBTC", 1),
			strings.Replace(publicTicker, `"symbol":"BTCUSDT"`, `"symbol":"AUSDT","status":"HALT"`, 1),
			`{"symbol":"BUSDT","lastPrice":"8","lowPrice":"9","highPrice":"11","volume":"1","quoteVolume":"1","priceChangePercent":"1"}`,
			`{"symbol":"CUSDT","lastPrice":"8"}`}
		return publicResponse(http.StatusOK, "["+strings.Join(rows, ",")+"]")
	})}
	items, err := NewBinance("https://feed.invalid", client).SpotMarkets(t.Context())
	if err != nil || calls != 1 || len(items) != 2 || items[1].Symbol != "测试USDT" {
		t.Fatal("unexpected ticker selection")
	}
	want := SpotTicker{Symbol: "BTCUSDT", Price: 10, Change: -1.5, High: 12, Low: 8, Volume: 31.5, Amount: 3}
	if items[0] != want {
		t.Fatal("incorrect price, percent or volume units")
	}
}

func TestSpotMarketsFallbackIsRestricted(t *testing.T) {
	for _, tc := range []struct {
		base   string
		status int
		retry  bool
	}{
		{"https://api.binance.com/", 0, true},
		{"https://feed.invalid", 0, false},
		{"https://api.binance.com", http.StatusTooManyRequests, false},
		{"https://api.binance.com", http.StatusForbidden, false},
		{"https://api.binance.com", http.StatusOK, false},
	} {
		calls := 0
		client := &http.Client{Transport: marketTransport(func(req *http.Request) (*http.Response, error) {
			calls++
			if calls == 1 {
				if tc.status == 0 {
					return nil, errors.New("unavailable")
				}
				return publicResponse(tc.status, "[]")
			}
			if req.URL.Host != "data-api.binance.vision" {
				t.Fatal("unexpected data host")
			}
			return publicResponse(http.StatusOK, "["+publicTicker+"]")
		})}
		_, err := NewBinance(tc.base, client).SpotMarkets(t.Context())
		if (err == nil) != tc.retry || (calls == 2) != tc.retry {
			t.Fatal("unexpected fallback")
		}
	}
}

func TestSpotHourlyRequiresClosedConsecutiveBars(t *testing.T) {
	now := time.Unix(1800000000, 0)
	end := now.Truncate(time.Hour).UnixMilli() - 1
	hour := time.Hour.Milliseconds()
	bar := func(last int64, price string) string {
		return fmt.Sprintf(`[%d,0,0,0,"%s",0,%d]`, last-hour+1, price, last)
	}
	for _, tc := range []struct {
		body string
		good bool
	}{
		{"[" + bar(end-hour, "10") + "," + bar(end, "12") + "]", true},
		{"[" + bar(end-hour*2, "10") + "," + bar(end, "12") + "]", false},
		{"[" + bar(end-hour, "10") + "]", false},
		{"[" + bar(end+hour, "10") + "]", false},
		{"[" + bar(end, "0") + "]", false},
		{"[" + bar(end-hour, "10") + ",null]", false},
		{"[" + bar(end-hour, "10") + ",[1,2,3]]", false},
		{"[" + bar(end-hour, "10") + "," + strings.Replace(bar(end, "12"), `"12"`, `12`, 1) + "]", true},
		{"[" + bar(end-hour, "10") + "," + strings.Replace(bar(end, "12"), "]", `,42,{"ignored":true}]`, 1) + "]", true},
		{"[]", false},
	} {
		client := &http.Client{Transport: marketTransport(func(req *http.Request) (*http.Response, error) {
			q := req.URL.Query()
			if req.URL.Path != "/api/v3/klines" || q.Get("symbol") != "BTCUSDT" || q.Get("endTime") != strconv.FormatInt(end, 10) || q.Get("interval") != "1h" || q.Get("limit") != "169" {
				t.Fatal("unexpected kline request")
			}
			return publicResponse(http.StatusOK, tc.body)
		})}
		got, err := NewBinance("https://feed.invalid", client).SpotHourly(t.Context(), "BTCUSDT", now)
		if tc.good != (err == nil) || tc.good && (len(got) != 2 || got[0] != 10 || got[1] != 12) {
			t.Fatal("incorrect hourly history validation")
		}
	}
}
