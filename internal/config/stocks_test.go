package config

import (
	"reflect"
	"strings"
	"testing"
)

func TestStocksSourceRoundTripAndWSValidation(t *testing.T) {
	const base = "equity_source: binance_stocks\nmarkets:\n  alpaca:\n    symbols: [QQQUSDT, AAPL]\n    strategies: []\nalerts: []\n"
	cfg, err := Parse([]byte(base))
	if err != nil {
		t.Fatal(err)
	}
	ws := reflect.ValueOf(cfg.Binance).FieldByName("StocksWSURL")
	if !ws.IsValid() || ws.String() != "wss://nbstream.binance.com/equity" {
		t.Fatal("missing stock WS default")
	}
	for _, endpoint := range []string{"wss://nbstream.binance.com/equity", "ws://127.0.0.1:1234/equity", "ws://[::1]:1234"} {
		got, err := Parse([]byte(base + "binance:\n  stocks_ws_url: " + endpoint + "\n"))
		if err != nil {
			t.Fatal(err)
		}
		raw, err := Marshal(got)
		if err != nil {
			t.Fatal(err)
		}
		restored, err := Parse(raw)
		if err != nil || !reflect.DeepEqual(got, restored) {
			t.Fatalf("roundtrip: %v", err)
		}
		if restored.Markets.Alpaca.Symbols[0] != "QQQUSDT" {
			t.Fatal("saved identity changed")
		}
	}
	for _, endpoint := range []string{"''", "https://example.invalid", "ws://example.invalid", "wss://u:SECRET@example.invalid", "wss://example.invalid?q=SECRET", "wss://example.invalid?", "wss://example.invalid#", "wss://example.invalid:0", "wss://example.invalid:65536", "wss://example.invalid:", "wss:opaque"} {
		_, err := Parse([]byte(base + "binance:\n  stocks_ws_url: " + endpoint + "\n"))
		if err == nil {
			t.Fatalf("accepted %q", endpoint)
		}
		if strings.Contains(err.Error(), "SECRET") {
			t.Fatal("secret leaked")
		}
	}
}
