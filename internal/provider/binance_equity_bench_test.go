package provider

import (
	"fmt"
	"net/http"
	"testing"
	"time"
)

// The same in-memory transport serves all cases. Catalog fetch and parsing
// happen before timing, as for symbols monitored within one cache interval.
func BenchmarkEquityCached(b *testing.B) {
	for _, size := range []int{100, 1000} {
		symbols := make([]string, size)
		for i := range symbols {
			symbols[i] = fmt.Sprintf("STOCK%d", i)
		}
		catalog := equityCatalog(symbols...)
		client := &http.Client{Transport: marketTransport(func(r *http.Request) (*http.Response, error) {
			switch r.URL.Path {
			case "/fapi/v1/exchangeInfo":
				return publicResponse(http.StatusOK, catalog)
			case "/fapi/v1/aggTrades":
				return publicResponse(http.StatusOK, `[{"p":"42","T":180000}]`)
			case "/fapi/v1/klines":
				return publicResponse(http.StatusOK, `[[60000,"42","43","41","42","1",119999],[120000,"43","44","42","43","1",179999]]`)
			default:
				return nil, errResponse
			}
		})}
		p := NewBinanceEquity("https://example.invalid", client)
		symbol := symbols[size/2]
		if _, err := p.resolve(b.Context(), symbol); err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprintf("resolve/%d", size), func(b *testing.B) {
			for b.Loop() {
				if _, err := p.resolve(b.Context(), symbol); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("latest/%d", size), func(b *testing.B) {
			for b.Loop() {
				if _, err := p.Latest(b.Context(), symbol); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("anchor/%d", size), func(b *testing.B) {
			target := time.UnixMilli(179999)
			for b.Loop() {
				if _, err := p.Anchor(b.Context(), symbol, target, time.Minute); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
