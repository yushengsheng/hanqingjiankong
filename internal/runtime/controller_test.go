package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
)

func testConfig(t *testing.T) config.Config {
	t.Helper()
	cfg := config.Config{
		PollInterval: time.Hour, RequestTimeout: time.Second, HistoryRetention: 24 * time.Hour,
		Database: "state.db", DryRun: true,
		EquitySource: "binance_stocks",
		Binance:      config.BinanceConfig{BaseURL: "https://api.binance.com", FuturesURL: "https://fapi.binance.com"},
		Webhook:      config.WebhookConfig{Timeout: time.Second, TTL: time.Minute, MaxAttempts: 1, RetryInterval: time.Second},
		Markets:      &config.MarketsConfig{Binance: config.MarketGroup{Symbols: []string{"BTCUSDT"}}},
	}
	endpoints := []config.Endpoint{{ID: "default", Name: "Test", URLEnv: "RUNTIME_TEST_WEBHOOK", HeadersEnv: "RUNTIME_TEST_HEADERS"}}
	strategy := config.Strategy{ID: "btc", Window: time.Minute, Threshold: 5, Direction: "both", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: 2 * time.Minute, MaxPriceAge: time.Minute}
	alerts := []config.SymbolAlert{{Market: "binance", Symbol: "BTCUSDT", Strategies: []config.AlertStrategy{{Strategy: strategy, WebhookID: "default"}}}}
	cfg, err := config.WithAlerts(cfg, alerts, endpoints)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func newController(t *testing.T, cfg config.Config, secrets map[string]string) *Controller {
	t.Helper()
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), secrets, slog.New(slog.NewTextHandler(io.Discard, nil)), io.Discard)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ctx, cancel := context.WithCancel(context.Background()); cancel(); _ = c.Run(ctx) })
	return c
}

func statusMap(t *testing.T, c *Controller) map[string]any {
	t.Helper()
	data, err := json.Marshal(c.Status(t.Context()))
	if err != nil {
		t.Fatal(err)
	}
	var status map[string]any
	if err := json.Unmarshal(data, &status); err != nil {
		t.Fatal(err)
	}
	return status
}

func waitFor(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not reached before deadline")
}

func runController(t *testing.T, c *Controller) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("Run did not stop")
		}
	})
	return cancel
}

func TestApplyValidatesRulesBeforeCommit(t *testing.T) {
	cfg := testConfig(t)
	c := newController(t, cfg, nil)
	cfg.Alerts[0].Strategies[0].Threshold = -1
	called := false
	if err := c.Apply(cfg, nil, func() error { called = true; return nil }); err == nil {
		t.Fatal("invalid rule accepted")
	}
	if called {
		t.Fatal("commit called for invalid rule")
	}
}

func TestFailedCommitReleasesCandidateDatabaseLock(t *testing.T) {
	cfg := testConfig(t)
	c := newController(t, cfg, nil)
	cfg.Database = filepath.Join(t.TempDir(), "candidate.db")
	if err := c.Apply(cfg, nil, func() error { return errors.New("disk full") }); err == nil {
		t.Fatal("failed commit accepted")
	}
	other, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), nil, nil, nil)
	if err != nil {
		t.Fatalf("candidate database lock leaked: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := other.Run(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestApplyCancelsObsoletePendingOutbox(t *testing.T) {
	cfg := testConfig(t)
	cfg.Database = filepath.Join(t.TempDir(), "state.db")
	cfg.DryRun = false
	cfg.Webhook.AllowHTTP = true
	c := newController(t, cfg, map[string]string{cfg.Endpoints[0].URLEnv: "http://127.0.0.1:1"})
	db, err := store.Open(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Now().UTC()
	q := model.Quote{Market: "binance", Symbol: "BTCUSDT", Feed: "spot", Time: now, Price: 110}
	a := q
	a.Price = 100
	a.Time = now.Add(-time.Minute)
	if event, err := db.Evaluate(context.Background(), cfg.Rules[0], q, a, now, time.Minute, false); err != nil || event == nil {
		t.Fatalf("seed outbox: %v %v", event, err)
	}
	cfg.Alerts[0].Strategies[0].Threshold = 20
	if err := c.Apply(cfg, map[string]string{cfg.Endpoints[0].URLEnv: "http://127.0.0.1:1"}, func() error {
		pending, err := db.Due(context.Background(), now, 20)
		if err != nil {
			return err
		}
		if len(pending) != 0 {
			t.Error("pending calls were not cancelled before commit")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	jobs, err := db.Due(context.Background(), now, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 0 {
		t.Fatalf("obsolete calls remain pending: %d", len(jobs))
	}
}

func TestDeliveryWorkerDoesNotBlockPolling(t *testing.T) {
	var requests atomic.Int64
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/aggTrades" {
			requests.Add(1)
			_ = json.NewEncoder(w).Encode([]map[string]any{{"p": "110", "T": time.Now().UnixMilli()}})
			return
		}
		target, _ := strconv.ParseInt(r.URL.Query().Get("endTime"), 10, 64)
		end := time.UnixMilli(target).Truncate(time.Minute).UnixMilli() - 1
		_ = json.NewEncoder(w).Encode([][]any{{end - time.Minute.Milliseconds() + 1, "0", "0", "0", "100", "0", end}})
	}))
	t.Cleanup(feed.Close)
	sent := make(chan struct{}, 1)
	release := make(chan struct{})
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case sent <- struct{}{}:
		default:
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(receiver.Close)
	t.Cleanup(func() { close(release) })
	cfg := testConfig(t)
	cfg.Binance.BaseURL = feed.URL
	cfg.DryRun = false
	cfg.PollInterval = time.Second
	cfg.Webhook.AllowHTTP = true
	cfg.Webhook.Timeout = 10 * time.Second
	c := newController(t, cfg, map[string]string{cfg.Endpoints[0].URLEnv: receiver.URL})
	runController(t, c)
	select {
	case <-sent:
	case <-time.After(3 * time.Second):
		t.Fatal("no webhook delivered")
	}
	before := requests.Load()
	waitFor(t, func() bool { return requests.Load() > before })
}

func TestApplySwitchesPollingWithoutRestart(t *testing.T) {
	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/aggTrades" {
			requests.Add(1)
			_ = json.NewEncoder(w).Encode([]map[string]any{{"p": "100", "T": time.Now().UnixMilli()}})
			return
		}
		_ = json.NewEncoder(w).Encode([]any{})
	}))
	defer server.Close()
	cfg := testConfig(t)
	cfg.Binance.BaseURL = server.URL
	c := newController(t, cfg, nil)
	runController(t, c)
	waitFor(t, func() bool { return requests.Load() >= 1 })
	cfg.PollInterval = time.Second
	commits := 0
	if err := c.Apply(cfg, nil, func() error {
		commits++
		if statusMap(t, c)["poll_interval"] != "1h0m0s" {
			t.Error("candidate became active before commit")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if commits != 1 {
		t.Fatalf("commit called %d times", commits)
	}
	waitFor(t, func() bool { return requests.Load() >= 3 })
	s := statusMap(t, c)
	if s["poll_interval"] != "1s" || s["config_revision"] != float64(2) || s["running"] != true {
		t.Fatalf("new runtime inactive: %#v", s)
	}
}

func TestApplyCommitFailureKeepsOldRuntime(t *testing.T) {
	cfg := testConfig(t)
	c := newController(t, cfg, nil)
	cfg.PollInterval = 2 * time.Second
	failure := errors.New("disk commit failed")
	calls := 0
	err := c.Apply(cfg, nil, func() error { calls++; return failure })
	if !errors.Is(err, failure) {
		t.Fatalf("got %v, want commit error", err)
	}
	if calls != 1 {
		t.Fatalf("commit called %d times", calls)
	}
	s := statusMap(t, c)
	if s["poll_interval"] != "1h0m0s" || s["config_revision"] != float64(1) {
		t.Fatalf("failed commit changed runtime: %#v", s)
	}
}

func TestApplyRejectsInvalidCandidateBeforeCommit(t *testing.T) {
	cfg := testConfig(t)
	c := newController(t, cfg, nil)
	cfg.DryRun = false
	called := false
	err := c.Apply(cfg, map[string]string{cfg.Endpoints[0].URLEnv: "http://untrusted.invalid/path?secret=never-log"}, func() error { called = true; return nil })
	if err == nil {
		t.Fatal("invalid candidate accepted")
	}
	if called {
		t.Fatal("commit called before candidate validation")
	}
	s := statusMap(t, c)
	if s["dry_run"] != true || s["config_revision"] != float64(1) {
		t.Fatalf("old runtime changed: %#v", s)
	}
}

func TestRunPollsLocalFeedAndReportsSafeStatus(t *testing.T) {
	requests := make(chan struct{}, 8)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/aggTrades" {
			requests <- struct{}{}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"p": "100", "T": time.Now().UnixMilli()}})
			return
		}
		_ = json.NewEncoder(w).Encode([]any{})
	}))
	defer server.Close()
	cfg := testConfig(t)
	cfg.Binance.BaseURL = server.URL
	c := newController(t, cfg, nil)
	runController(t, c)
	waitFor(t, func() bool { return len(requests) > 0 })
	waitFor(t, func() bool { s := statusMap(t, c); results, _ := s["last_results"].([]any); return len(results) == 1 })
	s := statusMap(t, c)
	if s["running"] != true || s["dry_run"] != true || s["poll_interval"] != "1h0m0s" || s["config_revision"] != float64(1) {
		t.Fatalf("unexpected runtime status: %#v", s)
	}
	if s["last_tick"] == "0001-01-01T00:00:00Z" {
		t.Fatal("last_tick not recorded")
	}
	if _, ok := s["stats"].(map[string]any); !ok {
		t.Fatalf("missing persistent stats: %#v", s)
	}
}
