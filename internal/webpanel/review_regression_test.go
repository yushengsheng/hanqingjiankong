package webpanel

import (
	"bytes"
	"errors"
	"fmt"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/config"
)

func loginFrom(p *Panel, address, password string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://127.0.0.1:18443/api/login", strings.NewReader(string(mustJSON(map[string]string{"username": "admin", "password": password}))))
	r.RemoteAddr = address
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}

func TestAtomicWriteDirectorySyncFailureStillCommits(t *testing.T) {
	var logs bytes.Buffer
	previousLogger := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previousLogger) })
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	syncCalls := 0
	err := atomicWriteWithDirSync(path, []byte("new"), func(dir *os.File) error {
		syncCalls++
		info, err := dir.Stat()
		if err != nil || !info.IsDir() {
			t.Error("directory sync did not receive an open directory")
		}
		data, err := os.ReadFile(path)
		if err != nil || string(data) != "new" {
			t.Error("directory sync must happen after rename")
		}
		return errors.New("directory sync unavailable: NEVER-LOG-THIS")
	})
	if err != nil {
		t.Errorf("successful rename reported uncommitted: %v", err)
	}
	if syncCalls != 1 {
		t.Fatalf("directory sync calls %d, want 1", syncCalls)
	}
	if !strings.Contains(logs.String(), "power-loss durability not guaranteed") || strings.Contains(logs.String(), "NEVER-LOG-THIS") || strings.Contains(logs.String(), path) {
		t.Fatal("directory-sync warning missing or leaked error/path")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != "new" {
		t.Fatal("committed bytes missing")
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("committed state is not private")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatal("atomic write left temporary files")
	}
}

func TestAtomicWriteRenameFailurePreservesTarget(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(path, "old")
	if err := os.WriteFile(marker, []byte("unchanged"), 0600); err != nil {
		t.Fatal(err)
	}
	syncCalls := 0
	err := atomicWriteWithDirSync(path, []byte("new"), func(*os.File) error { syncCalls++; return nil })
	if err == nil || syncCalls != 0 {
		t.Fatal("failed rename must report uncommitted without directory sync")
	}
	data, err := os.ReadFile(marker)
	if err != nil || string(data) != "unchanged" {
		t.Fatal("failed rename changed target")
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 {
		t.Fatal("failed rename left temporary files")
	}
}

func TestFailedCommitPreservesSavedStateAndRevision(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	if w := request(p, "POST", "/api/settings", string(mustJSON(p.publicSettings())), cookie, csrf); w.Code != 200 {
		t.Fatalf("baseline save: status %d", w.Code)
	}
	path := p.opt.StatePath
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	doc := p.publicSettings()
	oldRevision := doc.Revision
	oldPollInterval := p.cfg.PollInterval
	doc.PollInterval = "45s"
	// A regular state file cannot become the parent directory for a new file.
	p.opt.StatePath = filepath.Join(path, "child.json")
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 400 {
		t.Fatalf("failed commit reported successful save: status %d", w.Code)
	}
	after, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(before, after) || p.revision != oldRevision || p.cfg.PollInterval != oldPollInterval {
		t.Fatal("failed commit changed existing disk state, revision, or config")
	}
}

func TestManagedSerializedSizeBoundIsSharedWithLoader(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	// A large inherited, non-secret YAML value must not bypass the final bound
	// even when the incoming settings request and all credentials are small.
	p.cfg.Database = strings.Repeat("<", 50000)
	applyCalls := 0
	p.opt.Apply = func(_ config.Config, _ map[string]string, commit func() error) error { applyCalls++; return commit() }
	oldRevision := p.revision
	w := request(p, "POST", "/api/settings", string(mustJSON(p.publicSettings())), cookie, csrf)
	if w.Code != 400 || applyCalls != 0 || p.revision != oldRevision {
		t.Fatal("oversized serialized config reached Apply or changed revision")
	}
	if _, err := os.Stat(p.opt.StatePath); !os.IsNotExist(err) {
		t.Fatal("oversized serialized config was written")
	}
	p.cfg.Database = "test.db"
	data := mustJSON(savedState{Version: 1, Config: string(mustMarshalConfig(t, p.cfg)), Secrets: map[string]string{}})
	data = append(data, bytes.Repeat([]byte(" "), maxManagedStateBytes-len(data))...)
	if err := os.WriteFile(p.opt.StatePath, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadManaged(p.opt.StatePath, p.cfg); err != nil {
		t.Fatalf("loader rejected exact size boundary: %v", err)
	}
	if err := os.WriteFile(p.opt.StatePath, append(data, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadManaged(p.opt.StatePath, p.cfg); err == nil {
		t.Fatal("loader accepted one byte over size boundary")
	}
}

func TestEndpointLimitsOnSaveAndLoad(t *testing.T) {
	p := savedDeskFixture(t)
	e := p.cfg.Endpoints[0]
	for k, limit := range map[string]int{e.URLEnv: maxWebhookURLBytes, e.HeadersEnv: maxWebhookHeaderBytes} {
		values := cloneSecrets(p.secrets)
		values[k] = strings.Repeat("x", limit)
		if validateSecretLengths(p.cfg, values) != nil {
			t.Fatal("rejected allowed length")
		}
		values[k] += "x"
		if validateSecretLengths(p.cfg, values) == nil {
			t.Fatal("accepted oversized value")
		}
		body := mustJSON(savedState{Version: 1, Config: string(mustMarshalConfig(t, p.cfg)), Secrets: values})
		if err := atomicWrite(p.opt.StatePath, body); err != nil {
			t.Fatal(err)
		}
		if _, _, err := LoadManaged(p.opt.StatePath, p.cfg); err == nil {
			t.Fatal("oversized saved value accepted")
		}
	}
}

func TestFullLoginRateMapAllowsValidNewClient(t *testing.T) {
	p, _ := setupPanel(t)
	now := time.Now()
	// Seed real, unexpired failure windows without 1024 expensive PBKDF2 calls.
	for i := 0; i < 1024; i++ {
		p.rates[fmt.Sprintf("198.18.%d.%d", i/256, i%256)] = rateEntry{count: 1, until: now.Add(10*time.Minute + time.Duration(i)*time.Millisecond)}
	}
	p.rates["198.18.3.255"] = rateEntry{count: 8, until: now.Add(11 * time.Minute)}
	if w := loginFrom(p, "198.19.0.1:1234", "a-well-formed-wrong-password"); w.Code != 401 {
		t.Fatalf("new client's first wrong attempt: status %d", w.Code)
	}
	if w := loginFrom(p, "198.19.0.2:1234", "a-strong-test-password"); w.Code != 200 {
		t.Fatalf("unrelated failures locked out valid new client: status %d", w.Code)
	}
	if len(p.rates) > 1024 {
		t.Fatalf("login rate map grew to %d entries", len(p.rates))
	}
	if _, ok := p.rates["198.18.0.0"]; ok {
		t.Fatal("oldest failure window was not evicted")
	}
	if w := loginFrom(p, "198.18.3.255:1234", "a-strong-test-password"); w.Code != 429 {
		t.Fatalf("retained client's own rate limit lost: status %d", w.Code)
	}
}
