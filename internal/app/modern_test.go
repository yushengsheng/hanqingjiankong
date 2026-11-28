package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestModernCLIValidatesNamedTargetsInsteadOfLegacyWebhook(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := []byte("dry_run: false\nwebhook:\n url_env: EMPTY_LEGACY_URL\nmarkets:\n binance:\n  symbols: [BTCUSDT]\n  strategies: []\n alpaca:\n  symbols: []\n  strategies: []\nendpoints:\n - id: mine\n   name: named\n   url_env: NAMED_TEST_URL\n   headers_env: NAMED_TEST_HEADERS\nalerts:\n - market: binance\n   symbol: BTCUSDT\n   strategies:\n    - id: one\n      window: 1h\n      threshold_percent: 5\n      direction: both\n      webhook_id: mine\n")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EMPTY_LEGACY_URL", "")
	t.Setenv("NAMED_TEST_URL", "https://example.invalid/OnlyNamed")
	t.Setenv("NAMED_TEST_HEADERS", "")
	var out, errs bytes.Buffer
	if code := Run(context.Background(), []string{"--config", path, "--check"}, &out, &errs); code != 0 {
		t.Fatalf("named target precheck rejected: %d %s", code, errs.String())
	}
	t.Setenv("NAMED_TEST_URL", "")
	out.Reset()
	errs.Reset()
	if code := Run(context.Background(), []string{"--config", path, "--check"}, &out, &errs); code == 0 {
		t.Fatal("missing referenced named target must fail live validation")
	}
}
