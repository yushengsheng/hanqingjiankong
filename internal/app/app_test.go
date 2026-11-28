package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVersionReportsObservationWorkbenchRelease(t *testing.T) {
	var out, errs bytes.Buffer
	if code := Run(context.Background(), []string{"--version"}, &out, &errs); code != 0 || out.String() != "v0.9.0\n" {
		t.Fatalf("version code=%d out=%q err=%q", code, out.String(), errs.String())
	}
}

func TestCheckDoesNotCreateDatabaseOrSend(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("rules:\n  - id: btc\n    market: binance\n    symbol: BTCUSDT\n    window: 1h\n    direction: both\n    threshold_percent: 5\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := Run(context.Background(), []string{"--config", path, "--check"}, &out, &errs); code != 0 {
		t.Fatalf("code%d out%s err%s", code, out.String(), errs.String())
	}
	if !strings.Contains(out.String(), "有效") {
		t.Fatalf("missing successful validation: %s", out.String())
	}
	if _, err := os.Stat(filepath.Join(dir, "data")); !os.IsNotExist(err) {
		t.Fatal("--check must not create database")
	}
}

func TestMissingWebhookFailsBeforeLivePolling(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	t.Setenv("MARKET_WEBHOOK_URL", "")
	if err := os.WriteFile(path, []byte("dry_run: false\nrules:\n  - id: btc\n    market: binance\n    symbol: BTCUSDT\n    window: 1h\n    direction: both\n    threshold_percent: 5\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	if code := Run(context.Background(), []string{"--config", path, "--once"}, &out, &errs); code == 0 {
		t.Fatal("live mode without webhook must fail")
	}
	if !strings.Contains(errs.String(), "Webhook") {
		t.Fatalf("unclear missing webhook error %s", errs.String())
	}
}
