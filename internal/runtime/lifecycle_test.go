package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestConcurrentApplySerializesCommits(t *testing.T) {
	cfg := testConfig(t)
	c := newController(t, cfg, nil)
	var active atomic.Int64
	var overlap atomic.Bool
	var calls atomic.Int64
	var workers sync.WaitGroup
	for i := 0; i < 6; i++ {
		workers.Add(1)
		go func() {
			defer workers.Done()
			if err := c.Apply(cfg, nil, func() error {
				if active.Add(1) != 1 {
					overlap.Store(true)
				}
				defer active.Add(-1)
				_ = c.Status(t.Context())
				calls.Add(1)
				return nil
			}); err != nil {
				t.Error(err)
			}
		}()
	}
	workers.Wait()
	if overlap.Load() || calls.Load() != 6 {
		t.Fatalf("commit overlap=%t calls=%d", overlap.Load(), calls.Load())
	}
	if statusMap(t, c)["config_revision"] != float64(7) {
		t.Fatal("concurrent update lost revision")
	}
}

func TestApplyDoesNotCommitWhenOldOutboxCannotBeFenced(t *testing.T) {
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _ = json.NewEncoder(w).Encode([]any{}) }))
	t.Cleanup(feed.Close)
	cfg := testConfig(t)
	cfg.Binance.BaseURL = feed.URL
	// Verify polling continues whether failed Apply kept the same workers or
	// had to resume them; a replacement's immediate tick is not required.
	cfg.PollInterval = time.Second
	c := newController(t, cfg, nil)
	runController(t, c)
	waitFor(t, func() bool { return statusMap(t, c)["last_tick"] != "0001-01-01T00:00:00Z" })
	lastTick := statusMap(t, c)["last_tick"]
	if err := c.active.db.Close(); err != nil {
		t.Fatal(err)
	}
	called := false
	if err := c.Apply(cfg, nil, func() error { called = true; return nil }); err == nil {
		t.Fatal("update with unavailable outbox accepted")
	}
	if called {
		t.Fatal("configuration committed before obsolete outbox could be cancelled")
	}
	waitFor(t, func() bool { return statusMap(t, c)["last_tick"] != lastTick })
	if statusMap(t, c)["config_revision"] != float64(1) {
		t.Fatal("fence failure changed revision")
	}
}

func TestApplyAfterStopRejectsBeforeCommit(t *testing.T) {
	cfg := testConfig(t)
	c := newController(t, cfg, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
	called := false
	if err := c.Apply(cfg, nil, func() error { called = true; return nil }); err == nil {
		t.Fatal("stopped controller accepted update")
	}
	if called {
		t.Fatal("stopped controller committed update")
	}
}

func TestExplicitEmptyEndpointCannotUseEnvironment(t *testing.T) {
	cfg := testConfig(t)
	cfg.DryRun = false
	name := cfg.Endpoints[0].URLEnv
	t.Setenv(name, "https://example.invalid/receiver")
	c := newController(t, cfg, nil)
	if err := c.Apply(cfg, map[string]string{name: ""}, nil); err == nil {
		t.Fatal("explicitly cleared endpoint used environment fallback")
	}
}

func TestDatabaseLockReleasedOnStop(t *testing.T) {
	cfg := testConfig(t)
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	c, err := New(cfg, configPath, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := New(cfg, configPath, nil, nil, nil); err == nil {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_ = other.Run(ctx)
		t.Fatal("second controller acquired active database")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if statusMap(t, c)["running"] != false {
		t.Fatal("stopped status remains running")
	}
	other, err := New(cfg, configPath, nil, nil, nil)
	if err != nil {
		t.Fatalf("lock not released: %v", err)
	}
	if err := other.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFailedApplyKeepsPollingActive(t *testing.T) {
	var requests atomic.Int64
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/aggTrades" {
			requests.Add(1)
			_ = json.NewEncoder(w).Encode([]map[string]any{{"p": "100", "T": time.Now().UnixMilli()}})
			return
		}
		_ = json.NewEncoder(w).Encode([]any{})
	}))
	t.Cleanup(feed.Close)
	cfg := testConfig(t)
	cfg.PollInterval = time.Second
	cfg.Binance.BaseURL = feed.URL
	c := newController(t, cfg, nil)
	runController(t, c)
	waitFor(t, func() bool { return statusMap(t, c)["last_tick"] != "0001-01-01T00:00:00Z" })
	previousTick := statusMap(t, c)["last_tick"]
	cfg.PollInterval = time.Hour
	if err := c.Apply(cfg, nil, func() error { return io.ErrShortWrite }); err != io.ErrShortWrite {
		t.Fatalf("commit error %v", err)
	}
	waitFor(t, func() bool { return statusMap(t, c)["last_tick"] != previousTick })
	if statusMap(t, c)["config_revision"] != float64(1) {
		t.Fatal("revision changed after failure")
	}
}
