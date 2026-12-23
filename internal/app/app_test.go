package app

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const cliAlert = `markets:
  binance:
    symbols: [BTCUSDT]
endpoints:
  - id: named
    name: Test
    url_env: NAMED_TEST_URL
    headers_env: NAMED_TEST_HEADERS
alerts:
  - market: binance
    symbol: BTCUSDT
    strategies:
      - id: btc
        window: 1h
        direction: both
        threshold_percent: 5
        webhook_id: named
`

func TestVersionReportsObservationWorkbenchRelease(t *testing.T) {
	var out, errs bytes.Buffer
	if code := Run(context.Background(), []string{"--version"}, &out, &errs); code != 0 || out.String() != "v0.10.0\n" {
		t.Fatalf("version code=%d out=%q err=%q", code, out.String(), errs.String())
	}
}

func TestCheckDoesNotCreateDatabaseOrSend(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte(cliAlert), 0600); err != nil {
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
	t.Setenv("NAMED_TEST_URL", "")
	t.Setenv("NAMED_TEST_HEADERS", "")
	if err := os.WriteFile(path, []byte("dry_run: false\n"+cliAlert), 0600); err != nil {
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

func TestPanelUpgradePreflight(t *testing.T) {
	dir := t.TempDir()
	cfg, state := filepath.Join(dir, "base.yaml"), filepath.Join(dir, "panel.json")
	if err := os.WriteFile(cfg, []byte("markets: {}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(want bool, extra ...string) {
		t.Helper()
		var out, errs bytes.Buffer
		args := append([]string{"--config", cfg, "--check"}, extra...)
		code := Run(t.Context(), args, &out, &errs)
		if (code == 0) != want || strings.Contains(out.String()+errs.String(), "private-marker") {
			t.Fatalf("preflight status %d, expected valid=%v", code, want)
		}
	}
	managed := func(doc string, destinations map[string]string) {
		t.Helper()
		data, err := json.Marshal(map[string]any{"version": 1, "config": doc, "secrets": destinations})
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(state, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"--state-file", state}
	check(true, args...)
	managed("markets: {}\nalpaca: {}\n", nil)
	check(false, args...)
	check(true)
	t.Setenv("NAMED_TEST_URL", "")
	live := "dry_run: false\n" + cliAlert
	managed(live, nil)
	check(false, args...)
	managed(live, map[string]string{"NAMED_TEST_URL": "https://example.org/private-marker"})
	check(true, args...)
	check(false, "--state-file", "")
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 2 {
		t.Fatal("preflight wrote files or created a database")
	}
}
