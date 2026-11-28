package runtime

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/config"
)

func TestControllerImportsStockMarketCapsWithoutStockKey(t *testing.T) {
	cfg := testConfig(t)
	cfg.Rules = nil
	cfg.Markets = &config.MarketsConfig{}
	extreme := config.DefaultExtremeConfig()
	extreme.Enabled = false
	cfg.Extreme = &extreme
	c := newController(t, cfg, nil)
	path := filepath.Join(t.TempDir(), "state.stock-market-caps.json")
	if err := os.WriteFile(path, fmt.Appendf(nil, `{"version":1,"source":"Lifecycle fixture","as_of":%q,"symbols":{"AAPL":100}}`, time.Now().UTC().Format(time.RFC3339)), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableStockRadar("", nil, path); err != nil {
		t.Fatal(err)
	}
	if v := c.StockSymbols("", 0, 1); v.MarketCapStatus != "absent" {
		t.Fatalf("constructor performed input I/O: %+v", v)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(2 * time.Second):
			t.Error("controller did not stop its import worker")
		}
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		v := c.StockSymbols("", 0, 1)
		if v.MarketCapStatus == "ready" {
			if v.MarketCapGeneration == "none" || v.MarketCapSource != "Lifecycle fixture" || v.Total != 0 || v.MarketCapCount != 0 {
				t.Fatalf("import fabricated coverage or omitted source: %+v", v)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("no import from independent worker: %+v", c.StockSymbols("", 0, 1))
}
