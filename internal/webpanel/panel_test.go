package webpanel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/config"
)

func setupPanel(t *testing.T) (*Panel, string) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Parse([]byte(`markets:
  binance: {symbols: [BTCUSDT]}
  alpaca: {symbols: []}
endpoints:
  - {id: default, name: Test, url_env: TEST_PANEL_URL, headers_env: TEST_PANEL_HEADERS}
alerts: []
`))
	if err != nil {
		t.Fatal(err)
	}
	auth, err := MakeAuth("admin", "a-strong-test-password")
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Options{Config: cfg, StatePath: filepath.Join(dir, "panel-state.json"), Auth: auth, Apply: func(_ config.Config, _ map[string]string, commit func() error) error { return commit() }, Status: func(context.Context) any { return map[string]any{"running": true} }})
	if err != nil {
		t.Fatal(err)
	}
	return p, dir
}
func request(p *Panel, method, path, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://127.0.0.1:18443"+path, bytes.NewBufferString(body))
	r.Header.Set("Content-Type", "application/json")
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}
func login(t *testing.T, p *Panel) (*http.Cookie, string) {
	t.Helper()
	w := request(p, "POST", "/api/login", `{"username":"admin","password":"a-strong-test-password"}`, nil, "")
	if w.Code != 200 {
		t.Fatalf("login %d %s", w.Code, w.Body.String())
	}
	var body map[string]string
	json.Unmarshal(w.Body.Bytes(), &body)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatal("missing session")
	}
	if !cookies[0].HttpOnly || !cookies[0].Secure || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("insecure cookie")
	}
	return cookies[0], body["csrf"]
}
func TestAuthenticationAndCSRF(t *testing.T) {
	p, _ := setupPanel(t)
	if w := request(p, "GET", "/api/settings", "", nil, ""); w.Code != 401 {
		t.Fatalf("unauthed settings %d", w.Code)
	}
	if w := request(p, "POST", "/api/login", `{"username":"admin","password":"wrong"}`, nil, ""); w.Code != 401 {
		t.Fatalf("bad login %d", w.Code)
	}
	cookie, csrf := login(t, p)
	if csrf == "" {
		t.Fatal("missing CSRF")
	}
	if w := request(p, "POST", "/api/logout", `{}`, cookie, ""); w.Code != 403 {
		t.Fatalf("missing csrf %d", w.Code)
	}
	if w := request(p, "POST", "/api/logout", `{}`, cookie, csrf); w.Code != 200 {
		t.Fatal(w.Code)
	}
	if w := request(p, "GET", "/api/settings", "", cookie, ""); w.Code != 401 {
		t.Fatal("logout session remains valid")
	}
}
func TestSaveIsValidatedAtomicAndSecretsNeverReadBack(t *testing.T) {
	p, dir := setupPanel(t)
	cookie, csrf := login(t, p)
	w := request(p, "GET", "/api/settings", "", cookie, "")
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	var doc map[string]any
	json.Unmarshal(w.Body.Bytes(), &doc)
	doc["poll_interval"] = "15s"
	p.secrets[p.cfg.Endpoints[0].URLEnv] = "https://example.invalid/NEVER-READ-BACK"
	data, _ := json.Marshal(doc)
	w = request(p, "POST", "/api/settings", string(data), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("save %d %s", w.Code, w.Body.String())
	}
	w = request(p, "GET", "/api/settings", "", cookie, "")
	if bytes.Contains(w.Body.Bytes(), []byte("NEVER-READ-BACK")) {
		t.Fatal("secret leaked")
	}
	state, err := os.Stat(filepath.Join(dir, "panel-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	if state.Mode().Perm() != 0600 {
		t.Fatal("state must be private")
	}
	before, _ := os.ReadFile(filepath.Join(dir, "panel-state.json"))
	var current map[string]any
	json.Unmarshal(w.Body.Bytes(), &current)
	current["poll_interval"] = "0s"
	data, _ = json.Marshal(current)
	w = request(p, "POST", "/api/settings", string(data), cookie, csrf)
	if w.Code != 400 {
		t.Fatalf("invalid accepted %d", w.Code)
	}
	after, _ := os.ReadFile(filepath.Join(dir, "panel-state.json"))
	if !bytes.Equal(before, after) {
		t.Fatal("invalid save changed state")
	}
	// First form revision is stale now and must not overwrite a newer save.
	w = request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 409 {
		t.Fatalf("stale revision %d", w.Code)
	}
}
func TestCrossSiteIsRejectedAndRestartKeepsSavedConfig(t *testing.T) {
	p, dir := setupPanel(t)
	cookie, csrf := login(t, p)
	r := httptest.NewRequest("POST", "https://127.0.0.1:18443/api/logout", bytes.NewBufferString(`{}`))
	r.AddCookie(cookie)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", csrf)
	r.Header.Set("Origin", "https://evil.invalid")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("cross site accepted")
	}
	w = request(p, "GET", "/api/settings", "", cookie, "")
	var doc map[string]any
	json.Unmarshal(w.Body.Bytes(), &doc)
	doc["poll_interval"] = "20s"
	w = request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	cfg, secrets, err := LoadManaged(filepath.Join(dir, "panel-state.json"), p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.PollInterval != 20*time.Second || secrets == nil {
		t.Fatal("save did not survive restart")
	}
	if err = os.WriteFile(filepath.Join(dir, "panel-state.json"), []byte(`{"version":1,"config":"broken"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = LoadManaged(filepath.Join(dir, "panel-state.json"), p.cfg); err == nil {
		t.Fatal("corrupt saved state silently ignored")
	}
}

func TestFailedRuntimeApplyDoesNotChangeDiskOrRevision(t *testing.T) {
	p, dir := setupPanel(t)
	cookie, csrf := login(t, p)
	w := request(p, "GET", "/api/settings", "", cookie, "")
	var doc map[string]any
	json.Unmarshal(w.Body.Bytes(), &doc)
	if w = request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf); w.Code != 200 {
		t.Fatalf("baseline save: status %d", w.Code)
	}
	before, err := os.ReadFile(filepath.Join(dir, "panel-state.json"))
	if err != nil {
		t.Fatal(err)
	}
	w = request(p, "GET", "/api/settings", "", cookie, "")
	json.Unmarshal(w.Body.Bytes(), &doc)
	old := doc["revision"]
	doc["poll_interval"] = "25s"
	p.opt.Apply = func(config.Config, map[string]string, func() error) error {
		return errors.New("credentials=NEVER-LEAK")
	}
	w = request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 400 || strings.Contains(w.Body.String(), "NEVER-LEAK") {
		t.Fatal("unsafe error")
	}
	var failure map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &failure); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(failure["error"], "排队通知可能已取消") || !strings.Contains(failure["error"], "正在发送中的请求无法撤回") {
		t.Errorf("failed-save warning hides delivery side effects: %s", failure["error"])
	}
	after, err := os.ReadFile(filepath.Join(dir, "panel-state.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("failed runtime apply changed existing state")
	}
	w = request(p, "GET", "/api/settings", "", cookie, "")
	json.Unmarshal(w.Body.Bytes(), &doc)
	if doc["revision"] != old {
		t.Fatal("failed apply changed revision")
	}
}

func TestLoginRateLimitAndSecurityHeaders(t *testing.T) {
	p, _ := setupPanel(t)
	for i := 0; i < 8; i++ {
		w := request(p, "POST", "/api/login", `{"username":"admin","password":"bad"}`, nil, "")
		if w.Code != 401 {
			t.Fatalf("attempt%d status%d", i, w.Code)
		}
	}
	w := request(p, "POST", "/api/login", `{"username":"admin","password":"bad"}`, nil, "")
	if w.Code != 429 {
		t.Fatalf("missing brute force protection %d", w.Code)
	}
	if w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Frame-Options") != "DENY" || w.Header().Get("Content-Security-Policy") == "" {
		t.Fatal("security headers missing")
	}
}

func TestMalformedSavedJSONHasNoTrailingDocument(t *testing.T) {
	p, dir := setupPanel(t)
	data := mustJSON(savedState{Version: 1, Config: string(mustMarshalConfig(t, p.cfg)), Secrets: map[string]string{}})
	data = append(data, []byte("\n{}")...)
	path := filepath.Join(dir, "trailing.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := LoadManaged(path, p.cfg); err == nil {
		t.Fatal("managed state allowed trailing JSON document")
	}
}
func mustMarshalConfig(t *testing.T, c config.Config) []byte {
	t.Helper()
	b, e := config.Marshal(c)
	if e != nil {
		t.Fatal(e)
	}
	return b
}

func TestLiveRuleRequiresConfiguredWebhook(t *testing.T) {
	p, _ := setupPanel(t)
	p.cfg.DryRun = false
	p.secrets[p.cfg.Endpoints[0].URLEnv] = ""
	w := directAlertAPI(p, p.saveSymbolAlerts, alertFixtureBody(p, "binance", "BTCUSDT", "default"))
	if w.Code != 400 || len(p.cfg.Rules) != 0 {
		t.Fatal("saved a live rule without a Webhook")
	}
}

func TestAssetsAreServedWithoutAuthentication(t *testing.T) {
	p, _ := setupPanel(t)
	for _, path := range []string{"/", "/app.css", "/app.js"} {
		w := request(p, "GET", path, "", nil, "")
		if w.Code != 200 || w.Body.Len() == 0 {
			t.Fatalf("asset %s unavailable status%d", path, w.Code)
		}
	}
	if w := request(p, "GET", "/../../data/panel-login.json", "", nil, ""); w.Code != 404 {
		t.Fatalf("unexpected static path status%d", w.Code)
	}
}

func TestHTTPOnlyClientCannotCreateLoginSession(t *testing.T) {
	p, _ := setupPanel(t)
	r := httptest.NewRequest("POST", "http://127.0.0.1/api/login", bytes.NewBufferString(`{"username":"admin","password":"a-strong-test-password"}`))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal("unencrypted transport accepted credentials")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }
