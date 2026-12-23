package app

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestCLIValidatesNamedTargets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	data := []byte("dry_run: false\n" + cliAlert)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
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
