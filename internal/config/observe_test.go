package config

import (
	"reflect"
	"testing"
)

func TestObservationSymbolsWithoutStrategiesRoundTrip(t *testing.T) {
	cfg, err := Parse([]byte("dry_run: false\nmarkets:\n  binance:\n    symbols: [BTCUSDT, ETHUSDT]\n    strategies: []\n  alpaca:\n    symbols: [QQQ]\n    strategies: []\n"))
	if err != nil {
		t.Fatalf("observation-only symbols must be valid: %v", err)
	}
	if len(cfg.Rules) != 0 {
		t.Fatalf("fabricated strategies: %+v", cfg.Rules)
	}
	b, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, restored) {
		t.Fatal("observation symbols lost in round trip")
	}
}
