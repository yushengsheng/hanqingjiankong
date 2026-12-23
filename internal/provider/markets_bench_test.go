package provider

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

func BenchmarkBinanceStocksReceive(b *testing.B) {
	feed := NewBinanceStocks("wss://example.invalid", []string{"QQQ"})
	feed.connected = true
	prefix := fmt.Sprintf(`{"stream":"QQQ@quote","data":{"e":"quote","s":"QQQ","bp":"100","ap":"102","T":%d,"E":`, time.Now().Add(-time.Second).UnixMilli())
	row := make([]byte, len(prefix), len(prefix)+32)
	copy(row, prefix)
	var seq int64
	for b.Loop() {
		seq++
		row = strconv.AppendInt(row[:len(prefix)], seq, 10)
		feed.receive(append(row, '}', '}'))
		q, err := feed.Latest(b.Context(), "QQQ")
		if err != nil || q.Price != 101 {
			b.Fatal("missing stream quote")
		}
	}
}

func BenchmarkStockHistoryStart(b *testing.B) {
	now := time.Date(2026, time.March, 12, 21, 0, 0, 0, time.UTC)
	for b.Loop() {
		start, err := stockHistoryStart("QQQ", now)
		if err != nil || start.Day() != 27 || start.Hour() != 0 {
			b.Fatal("wrong window across DST")
		}
	}
}

func BenchmarkHourlyHistory(b *testing.B) {
	now := time.Unix(1800000000, 0).UTC()
	end := now.Truncate(time.Hour).UnixMilli() - 1
	hour := time.Hour.Milliseconds()
	bars := make([]string, hourlyLimit)
	for i := range bars {
		closeAt := end - int64(len(bars)-1-i)*hour
		bars[i] = fmt.Sprintf(`[%d,"100.21","110.20","98.00","107.20","26.23",%d,"307.81",41,"8.0","564.12","0"]`, closeAt-hour+1, closeAt)
	}
	body := "[" + strings.Join(bars, ",") + "]"
	client := &http.Client{Transport: marketTransport(func(r *http.Request) (*http.Response, error) {
		if strings.HasSuffix(r.URL.Path, "/exchangeInfo") {
			return publicResponse(http.StatusOK, equityMetadata)
		}
		return publicResponse(http.StatusOK, body)
	})}
	spot := NewBinance("https://example.invalid", client)
	equity := NewBinanceEquity("https://example.invalid", client)
	if _, err := equity.resolve(b.Context(), "QQQ"); err != nil {
		b.Fatal(err)
	}
	for _, name := range []string{"spot", "equity"} {
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				var prices []float64
				var err error
				if name == "spot" {
					prices, err = spot.SpotHourly(b.Context(), "BTCUSDT", now)
				} else {
					prices, err = equity.Hourly(b.Context(), "QQQ", now)
				}
				if err != nil || len(prices) != hourlyLimit || prices[hourlyLimit-1] != 107.2 {
					b.Fatal("unexpected closing prices")
				}
			}
		})
	}
}

func BenchmarkStockSessionBatch(b *testing.B) {
	symbols := make([]string, 100)
	rows := make([]string, len(symbols))
	for i := range symbols {
		symbols[i] = fmt.Sprintf("SYM%d", i)
		rows[i] = fmt.Sprintf(`{"s":%q,"mp":"POST","lrc":"123.45","prc":"120.00","tc":"123.45"}`, symbols[i])
	}
	body := []byte(`{"stream":"price","data":{"e":"price","rates":[` + strings.Join(rows, ",") + `]}}`)
	feed := NewBinanceStocks("wss://example.invalid", symbols)
	feed.connected = true
	for b.Loop() {
		feed.receive(body)
		if session := feed.StockSession(symbols[len(symbols)-1]); session.Close != 123.45 || session.PreviousClose != 120 {
			b.Fatal("missing session")
		}
	}
}
