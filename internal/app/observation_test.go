package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckStockObservationWithoutTargets(t *testing.T) {
	for _, source := range []string{"binance_stocks", "binance_futures"} {
		path := filepath.Join(t.TempDir(), "config.yaml")
		cfg := "dry_run: false\nequity_source: " + source + "\nmarkets:\n  alpaca:\n    symbols: [QQQ]\n"
		if err := os.WriteFile(path, []byte(cfg), 0600); err != nil {
			t.Fatal(err)
		}
		var out, errs bytes.Buffer
		if code := Run(context.Background(), []string{"--config", path, "--check"}, &out, &errs); code != 0 {
			t.Fatalf("stock observation check failed for %s: %d", source, code)
		}
	}
}
