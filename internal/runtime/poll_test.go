package runtime

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestPollUsesOneFreshSpotQuotePerCycle(t *testing.T) {
	var latest, history atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/aggTrades" {
			n := latest.Add(1)
			fmt.Fprintf(w, `[{"p":"%d","T":%d}]`, 100+n, time.Now().UnixMilli())
			return
		}
		history.Add(1)
		fmt.Fprint(w, `[]`)
	}))
	defer srv.Close()
	cfg := testConfig(t)
	cfg.Binance.BaseURL = srv.URL
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.active.close()
	for cycle := 1; cycle <= 2; cycle++ {
		c.tick(t.Context(), c.active)
		if len(c.results) != 1 || len(c.watchQuotes) != 1 {
			t.Fatal("missing alert result or observation")
		}
		result, watch := c.results[0], c.watchQuotes[0]
		if result.Status != "warming_up" || watch.Status != "watching" {
			t.Fatal("independent statuses lost")
		}
		if latest.Load() != int32(cycle) || history.Load() != int32(cycle) || result.Price != float64(100+cycle) || watch.Price != result.Price || !watch.QuoteTime.Equal(result.QuoteTime) {
			t.Fatalf("cycle %d made %d latest and %d history requests", cycle, latest.Load(), history.Load())
		}
	}
}
