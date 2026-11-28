package provider

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

var _ Feed = (*Binance)(nil)
var _ Feed = (*Alpaca)(nil)

func TestInvalidRequestParametersMakeNoHTTPRequests(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); _, _ = w.Write([]byte(`[]`)) }))
	defer server.Close()
	for _, feed := range []Feed{NewBinance(server.URL, server.Client()), NewAlpaca(server.URL, server.URL, "key", "secret", "iex", server.Client())} {
		for _, symbol := range []string{"", " ", "AAPL,MSFT", "../AAPL", "AAPL\n", "AAPL/evil"} {
			if _, err := feed.Latest(context.Background(), symbol); err == nil {
				t.Fatalf("accepted symbol %q", symbol)
			}
			if _, err := feed.Anchor(context.Background(), symbol, time.Now(), time.Minute); err == nil {
				t.Fatalf("accepted anchor symbol %q", symbol)
			}
		}
		for _, args := range []struct {
			target    time.Time
			tolerance time.Duration
		}{{time.Time{}, time.Minute}, {time.Now(), -time.Second}, {time.Unix(0, 0), time.Minute}} {
			if _, err := feed.Anchor(context.Background(), "AAPL", args.target, args.tolerance); err == nil {
				t.Fatal("accepted invalid historical range")
			}
		}
	}
	invalidFeed := NewAlpaca(server.URL, server.URL, "key", "secret", "delayed_sip", server.Client())
	if _, err := invalidFeed.Latest(context.Background(), "AAPL"); err == nil {
		t.Fatal("accepted unsupported feed")
	}
	if _, err := invalidFeed.Anchor(context.Background(), "AAPL", time.Now(), time.Minute); err == nil {
		t.Fatal("accepted unsupported anchor feed")
	}
	if hits.Load() != 0 {
		t.Fatalf("invalid input caused %d HTTP requests", hits.Load())
	}
}
