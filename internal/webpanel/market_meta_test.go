package webpanel

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type metaTransport func(*http.Request) (*http.Response, error)

func (f metaTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestMarketMetaCache(t *testing.T) {
	var calls atomic.Int32
	client := &http.Client{Transport: metaTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != marketMetaURL || r.Method != "GET" || len(r.Header) != 0 {
			t.Error("unexpected catalog request")
		}
		payload := `{"success":true,"data":[
			{"s":"BTCUSDT","b":"BTC","q":"USDT","an":"Bitcoin","st":"TRADING","cs":19500000,"ts":"0.01"},
			{"s":"BTCUSDT","b":"BTC","q":"USDT","an":"Duplicate","st":"TRADING","cs":42},
			{"s":"ETHUSDT","b":"ETH","q":"USDT","an":"Ethereum","st":"TRADING","cs":null},
			{"s":"SOLUSDT","b":"SOL","q":"USDT","an":"SOL","st":"TRADING","cs":"123.4"},
			{"s":"BTCUSDC","b":"BTC","q":"USDC","an":"Bitcoin","st":"TRADING","cs":42},
			{"s":"TESTUSDT","b":"TEST","q":"USDT","an":"Test","st":"HALT","cs":42},
			{"s":"WRONGUSDT","b":"OTHER","q":"USDT","an":"Wrong","st":"TRADING","cs":5}
		]}`
		if calls.Add(1) > 1 {
			payload = `{"success":false}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
	})}
	var cache marketMetaCache
	var wait sync.WaitGroup
	for range 6 {
		wait.Go(func() {
			v := cache.get(context.Background(), client)
			if len(v.Items) != 3 || v.Stale || v.Items[0] != (marketMetaItem{"BTCUSDT", "Bitcoin", 19500000}) ||
				v.Items[1] != (marketMetaItem{"ETHUSDT", "Ethereum", 0}) || v.Items[2] != (marketMetaItem{"SOLUSDT", "", 123.4}) {
				t.Error("incorrect metadata")
			}
		})
	}
	wait.Wait()
	if calls.Load() != 1 {
		t.Fatal("concurrent refreshes were not combined")
	}
	first := cache.data
	checkMarketSnapshot(t, first.reply, first)
	cache.retryAt = time.Time{}
	for range 2 {
		if v := cache.get(context.Background(), client); !v.Stale || len(v.Items) != 3 || calls.Load() != 2 {
			t.Fatal("refresh failure discarded snapshot or retried too soon")
		}
	}
	checkMarketSnapshot(t, cache.data.reply, cache.data)
	checkMarketSnapshot(t, first.reply, first)
	cache.data.UpdatedAt = time.Now().Add(-7 * time.Hour)
	if len(cache.get(context.Background(), client).Items) > 0 {
		t.Fatal("expired snapshot was returned")
	}
}

func TestMarketMetaRejectsInvalidResponse(t *testing.T) {
	for _, payload := range []string{`{"success":true,"data":[]}`, `{"success":true,"data":[}`, strings.Repeat(" ", marketMetaLimit+1)} {
		client := &http.Client{Transport: metaTransport(func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(payload))}, nil
		})}
		if _, err := fetchMarketMeta(context.Background(), client); err == nil {
			t.Fatal("invalid public catalog accepted")
		}
	}
}

func TestMarketMetaRoute(t *testing.T) {
	p, _ := setupPanel(t)
	const path = "/api/market-meta"
	if w := request(p, "GET", path, "", nil, ""); w.Code != http.StatusUnauthorized {
		t.Fatalf("unauthorized status %d", w.Code)
	}
	cookie, _ := login(t, p)
	p.meta.data = marketMetaSnapshot{UpdatedAt: time.Now(), Items: []marketMetaItem{{"BTCUSDT", "Bitcoin", 19500000}}}
	p.meta.retryAt = time.Now().Add(time.Hour)
	p.cfg.Binance.BaseURL = "https://api.binance.com/"
	if w := request(p, "GET", path, "", cookie, ""); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"name":"Bitcoin"`) {
		t.Fatalf("metadata status %d", w.Code)
	}
	p.cfg.Binance.BaseURL = "https://custom.invalid"
	if w := request(p, "GET", path, "", cookie, ""); w.Code != http.StatusServiceUnavailable {
		t.Fatal("custom provider should not receive public catalog data")
	}
}
