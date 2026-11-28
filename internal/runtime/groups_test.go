package runtime

import (
	"context"
	"io"
	"marketwatch/internal/config"
	"path/filepath"
	"testing"
)

func TestGroupedIdleRuntimeDoesNotRequireCredentials(t *testing.T) {
	cfg, err := config.Parse([]byte("dry_run: false\nmarkets:\n binance:\n  symbols: []\n  strategies: []\n alpaca:\n  symbols: []\n  strategies: []\n"))
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), map[string]string{cfg.Webhook.URLEnv: ""}, nil, io.Discard)
	if err != nil {
		t.Fatalf("idle runtime should not require webhook: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err = c.Run(ctx); err != nil {
		t.Fatal(err)
	}
}
