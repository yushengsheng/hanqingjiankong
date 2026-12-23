package app

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/store"
)

func TestDiagnosticsReportsRunningBuildVersion(t *testing.T) {
	previous := Version
	Version = "fixture-v0.8.12"
	t.Cleanup(func() { Version = previous })
	callback := newDiagnosticsReader(filepath.Join(t.TempDir(), "config.yaml"))
	if got := callback(context.Background(), config.Config{}).Version; got != Version {
		t.Fatalf("diagnostics build version = %q, want running build %q", got, Version)
	}
}

func TestDiagnosticsLoopbackServeWiring(t *testing.T) {
	f := lifecycleFixture(t)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	done := make(chan int, 1)
	logs := make(webLogLines, 64)
	go func() {
		done <- serveWeb(ctx, f.cfg, nil, f.configPath, f.statePath, f.authPath, "", "", address, io.Discard, logs, true, f.authPath+".setup")
	}()
	defer func() {
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("server exit %d", code)
			}
		case <-time.After(3 * time.Second):
			t.Error("server failed to stop")
		}
	}()
	ready := false
	for !ready {
		select {
		case line := <-logs:
			var entry struct{ Listen string }
			if json.Unmarshal([]byte(line), &entry) == nil && entry.Listen == address {
				ready = true
			}
		case <-ctx.Done():
			t.Fatal("server not ready")
		}
	}
	client := &http.Client{Timeout: 5 * time.Second}
	call := func(method, path, body string, cookie *http.Cookie) (int, []byte, []*http.Cookie) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, "http://"+address+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Real-IP", "127.0.0.1")
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
		return response.StatusCode, data, response.Cookies()
	}
	if code, _, _ := call("GET", "/api/diagnostics", "", nil); code != 401 {
		t.Fatalf("anonymous %d", code)
	}
	body, _ := json.Marshal(map[string]string{"username": f.username, "password": f.password})
	code, _, cookies := call("POST", "/api/login", string(body), nil)
	if code != 200 || len(cookies) != 1 {
		t.Fatal("temporary login failed")
	}
	code, data, _ := call("GET", "/api/diagnostics", "", cookies[0])
	if code != 200 {
		t.Fatalf("diagnostics %d %s", code, data)
	}
	var doc struct {
		Version           string
		Telegram, Webhook struct {
			Available bool
			Error     string
			Counts    map[string]int64
		}
	}
	if err = json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != Version || !doc.Webhook.Available || !doc.Telegram.Available || doc.Telegram.Error != "" || doc.Telegram.Counts == nil || strings.Contains(string(data), f.configPath) {
		t.Fatal("unsafe or incomplete diagnostics")
	}
}

func TestDiagnosticsUsesCurrentConfigAndDryRunStore(t *testing.T) {
	home := t.TempDir()
	configPath := filepath.Join(home, "config", "monitor.yaml")
	cfg := config.Config{Database: "current.db"}
	path := filepath.Join(filepath.Dir(configPath), cfg.Database)
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	callback := newDiagnosticsReader(configPath)
	first := callback(context.Background(), cfg)
	if !first.Webhook.Available || !first.Telegram.Available {
		t.Fatalf("wrong active storage: %+v", first)
	}
	cfg.DryRun = true
	second := callback(context.Background(), cfg)
	if second.Webhook.Available || second.Telegram.Available || second.Webhook.Counts != nil || second.Telegram.Counts != nil {
		t.Fatal("dry-run switch reused live DB or cached health")
	}
	db, err = store.Open(path + ".dry-run")
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	// A separate reader bypasses the intentionally cached failed snapshot.
	second = newDiagnosticsReader(configPath)(context.Background(), cfg)
	if !second.Webhook.Available || !second.Telegram.Available {
		t.Fatal("dry-run storage not resolved")
	}
	cfg.Database = "reloaded.db"
	cfg.DryRun = false
	if third := callback(context.Background(), cfg); third.Webhook.Available || third.Telegram.Available {
		t.Fatal("hot reload ignored current database")
	}
	if first.Version != Version || first.CheckedAt.Location() != time.UTC {
		t.Fatal("invalid version/time")
	}
}
