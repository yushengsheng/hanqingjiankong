package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCheckAlpacaWithoutCredentialsDoesNotBlock(t *testing.T) {
	t.Setenv("ALPACA_API_KEY", "")
	t.Setenv("ALPACA_SECRET_KEY", "")
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte("rules:\n - id: stock\n   market: alpaca\n   symbol: QQQ\n   window: 1h\n   threshold_percent: 5\n   direction: both\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := Run(context.Background(), []string{"--config", path, "--check"}, &out, &errs); code != 0 {
		t.Fatalf("credential-free precheck blocked: %d %s", code, errs.String())
	}
}
