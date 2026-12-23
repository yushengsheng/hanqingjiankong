package runtime

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"testing"
	"time"
)

func triggerFeed(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/aggTrades" {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"p": "110", "T": time.Now().UnixMilli()}})
			return
		}
		target, _ := strconv.ParseInt(r.URL.Query().Get("endTime"), 10, 64)
		end := time.UnixMilli(target).Truncate(time.Minute).UnixMilli() - 1
		_ = json.NewEncoder(w).Encode([][]any{{end - time.Minute.Milliseconds() + 1, "0", "0", "0", "100", "0", end}})
	}))
	t.Cleanup(server.Close)
	return server
}

func resultStatus(t *testing.T, c *Controller) string {
	t.Helper()
	results, _ := statusMap(t, c)["last_results"].([]any)
	if len(results) != 1 {
		return ""
	}
	result, _ := results[0].(map[string]any)
	status, _ := result["status"].(string)
	return status
}

func TestRestartAndDryRunSwitchKeepSeparatePersistentState(t *testing.T) {
	feed := triggerFeed(t)
	var deliveries atomic.Int64
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		deliveries.Add(1)
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(receiver.Close)
	cfg := testConfig(t)
	cfg.Binance.BaseURL = feed.URL
	cfg.Webhook.AllowHTTP = true
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	first, err := New(cfg, configPath, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cancelFirst := runController(t, first)
	waitFor(t, func() bool { return resultStatus(t, first) == "triggered" })
	cancelFirst()
	waitFor(t, func() bool { return statusMap(t, first)["running"] == false })
	second, err := New(cfg, configPath, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	runController(t, second)
	waitFor(t, func() bool { return resultStatus(t, second) == "observed" })
	if events := statusMap(t, second)["stats"].(map[string]any)["events"]; events != float64(1) {
		t.Fatalf("restart duplicated dry event: %v", events)
	}
	cfg.DryRun = false
	secrets := map[string]string{cfg.Endpoints[0].URLEnv: receiver.URL}
	if err := second.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return deliveries.Load() == 1 })
	for _, name := range []string{"state.db", "state.db.dry-run"} {
		if _, err := os.Stat(filepath.Join(filepath.Dir(configPath), name)); err != nil {
			t.Fatal(err)
		}
	}
	cfg.DryRun = true
	if err := second.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return resultStatus(t, second) == "observed" })
	cfg.DryRun = false
	if err := second.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return resultStatus(t, second) == "observed" })
	if deliveries.Load() != 1 {
		t.Fatalf("mode switch duplicated call: %d", deliveries.Load())
	}
}

func TestApplyStopsOldSenderBeforeStartingReplacement(t *testing.T) {
	feed := triggerFeed(t)
	oldStarted := make(chan struct{}, 1)
	oldCancelled := make(chan struct{})
	release := make(chan struct{})
	var oldActive atomic.Bool
	oldReceiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		oldActive.Store(true)
		select {
		case oldStarted <- struct{}{}:
		default:
		}
		select {
		case <-r.Context().Done():
		case <-release:
		}
		oldActive.Store(false)
		close(oldCancelled)
	}))
	t.Cleanup(oldReceiver.Close)
	t.Cleanup(func() { close(release) })
	newStarted := make(chan bool, 1)
	newReceiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		newStarted <- oldActive.Load()
		w.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(newReceiver.Close)
	cfg := testConfig(t)
	cfg.Binance.BaseURL = feed.URL
	cfg.DryRun = false
	cfg.Webhook.AllowHTTP = true
	cfg.Webhook.Timeout = 10 * time.Second
	c := newController(t, cfg, map[string]string{cfg.Endpoints[0].URLEnv: oldReceiver.URL})
	runController(t, c)
	select {
	case <-oldStarted:
	case <-time.After(3 * time.Second):
		t.Fatal("old sender did not start")
	}
	cfg.Alerts[0].Strategies[0].Threshold = 6
	if err := c.Apply(cfg, map[string]string{cfg.Endpoints[0].URLEnv: newReceiver.URL}, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-oldCancelled:
	case <-time.After(time.Second):
		t.Fatal("old HTTP context was not cancelled")
	}
	select {
	case overlap := <-newStarted:
		if overlap {
			t.Fatal("replacement sender overlapped old sender")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("replacement sender did not start")
	}
}

func TestRootCancellationInterruptsActiveProviderRequest(t *testing.T) {
	started := make(chan struct{}, 1)
	cancelled := make(chan struct{})
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started <- struct{}{}
		<-r.Context().Done()
		close(cancelled)
	}))
	t.Cleanup(feed.Close)
	cfg := testConfig(t)
	cfg.Binance.BaseURL = feed.URL
	cfg.RequestTimeout = time.Minute
	c := newController(t, cfg, nil)
	cancel := runController(t, c)
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("provider did not start")
	}
	cancel()
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Fatal("provider context not cancelled")
	}
	waitFor(t, func() bool { return statusMap(t, c)["running"] == false })
	if err := c.Run(context.Background()); err == nil {
		t.Fatal("controller allowed restart after stop")
	}
}
