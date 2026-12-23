package webpanel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"marketwatch/internal/provider"
)

type countedMarket struct{ encodes atomic.Int32 }

func (m *countedMarket) MarshalJSON() ([]byte, error) {
	m.encodes.Add(1)
	return []byte(boardFixture), nil
}

func TestCachedMarketEncodesOncePerVariant(t *testing.T) {
	var source countedMarket
	reply := cachedMarket(&source)
	for i, coding := range []string{"gzip", "gzip;q=0", "gzip"} {
		req := httptest.NewRequest(http.MethodGet, boardURL, nil)
		req.Header.Set("Accept-Encoding", coding)
		var group sync.WaitGroup
		responses := make([]*httptest.ResponseRecorder, 8)
		for j := range responses {
			responses[j] = httptest.NewRecorder()
			group.Go(func() { reply(responses[j], req) })
		}
		group.Wait()
		for _, w := range responses {
			assertVary(t, w.Header(), "Accept-Encoding")
			if (w.Header().Get("Content-Encoding") == "gzip") != (coding == "gzip") || string(transportBody(t, w)) != boardFixture+"\n" {
				t.Fatal("wrong representation for cached snapshot")
			}
		}
		if source.encodes.Load() != min(2, int32(i+1)) {
			t.Fatal("re-encoded an unchanged response or precomputed an unused representation")
		}
	}
}

func checkMarketSnapshot(t *testing.T, reply marketResponse, snapshot any) {
	t.Helper()
	want, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	for _, coding := range []string{"identity", "gzip"} {
		req := httptest.NewRequest(http.MethodGet, boardURL, nil)
		req.Header.Set("Accept-Encoding", coding)
		w := httptest.NewRecorder()
		reply(w, req)
		if !bytes.Equal(transportBody(t, w), append(want, '\n')) {
			t.Fatal("wire data does not match the current snapshot")
		}
	}
}

// The exchange is never contacted. Seed the snapshot once and time the same
// handler hit as a second tab or a refresh within the 30-second interval.
func BenchmarkMarketCacheHit(b *testing.B) {
	var p Panel
	tickers := make([]provider.SpotTicker, 500)
	names := make([]marketMetaItem, len(tickers))
	for i := range tickers {
		symbol := fmt.Sprintf("COIN%dUSDT", i)
		tickers[i] = provider.SpotTicker{
			Symbol: symbol, Price: float64(i+1) / 100, High: float64(i+2) / 100, Low: float64(i+1) / 120,
			Volume: float64(i+1) * 13579, Amount: float64(i+1) * 222, Change: float64(i-250) / 123,
		}
		names[i] = marketMetaItem{Symbol: symbol, Name: fmt.Sprintf("Coin %d", i), Supply: float64(i+1) * 123456}
	}
	now := time.Now().UTC()
	p.board.retryAt = now.Add(time.Hour)
	p.board.publish(&marketSnapshot{Market: "binance", UpdatedAt: now, Items: tickers})
	p.meta.retryAt = p.board.retryAt
	p.meta.data = marketMetaSnapshot{UpdatedAt: now, Items: names}
	for _, route := range []struct {
		name, path string
		handler    func(http.ResponseWriter, *http.Request, string, time.Duration)
	}{
		{"spot", boardURL, p.markets},
		{"meta", "/api/market-meta", p.marketMeta},
	} {
		for _, coding := range []string{"identity", "gzip"} {
			b.Run(route.name+"/"+coding, func(b *testing.B) {
				req := httptest.NewRequest("GET", route.path, nil)
				req.Header.Set("Accept-Encoding", coding)
				hit := func() {
					w := httptest.NewRecorder()
					route.handler(w, req, "https://api.binance.com", time.Second)
					if w.Code != http.StatusOK || w.Body.Len() < 1000 || (w.Header().Get("Content-Encoding") == "gzip") != (coding == "gzip") {
						b.Fatal("incorrect snapshot")
					}
				}
				hit()
				b.ReportAllocs()
				for b.Loop() {
					hit()
				}
			})
		}
	}
}

func TestCancelledChartDoesNotConsumeBudget(t *testing.T) {
	var cache historyCache
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, status := cache.get(ctx, "BTCUSDT", time.Minute, func(time.Time) (marketHistory, error) {
		t.Error("started a download with an already cancelled context")
		return marketHistory{}, context.Canceled
	})
	if status != http.StatusServiceUnavailable || cache.active != 0 || cache.requests != 0 {
		t.Fatalf("cancelled request status=%d active=%d requests=%d", status, cache.active, cache.requests)
	}
}

func TestCancelledChartDoesNotFailOtherViewers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache historyCache
		leader, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			_, status := cache.get(leader, "BTCUSDT", time.Minute, func(time.Time) (marketHistory, error) {
				<-leader.Done()
				return marketHistory{}, leader.Err()
			})
			if status != http.StatusServiceUnavailable {
				t.Errorf("leader status %d", status)
			}
		}()
		synctest.Wait()
		for range 5 {
			go func() {
				data, status := cache.get(t.Context(), "BTCUSDT", time.Minute, func(time.Time) (marketHistory, error) {
					return marketHistory{Symbol: "BTCUSDT"}, nil
				})
				if status != http.StatusOK || data.Symbol != "BTCUSDT" {
					t.Errorf("coalesced request failed, status %d", status)
				}
			}()
		}
		synctest.Wait()
		cancel()
		synctest.Wait()
		if cache.active != 0 || cache.requests != 2 {
			t.Fatalf("expected a single replacement, active=%d requests=%d", cache.active, cache.requests)
		}
	})
}

func TestCancelledCatalogWaiter(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var cache marketMetaCache
		unblock := make(chan struct{})
		var calls atomic.Int32
		client := &http.Client{Transport: metaTransport(func(*http.Request) (*http.Response, error) {
			calls.Add(1)
			<-unblock
			return nil, context.DeadlineExceeded
		})}
		go cache.get(t.Context(), client)
		synctest.Wait()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan struct{})
		go func() { cache.get(ctx, client); close(done) }()
		synctest.Wait()
		cancel()
		synctest.Wait()
		select {
		case <-done:
		default:
			t.Error("cancelled request blocked on a different reader")
		}
		close(unblock)
		synctest.Wait()
		if calls.Load() != 1 {
			t.Fatal("extra catalog fetch")
		}
	})
}
