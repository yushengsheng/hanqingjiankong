package webpanel

import (
	"context"
	"encoding/json"
	"marketwatch/internal/config"
	"marketwatch/internal/diagnostics"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDiagnosticsAuthenticatedReadOnlyRoute(t *testing.T) {
	p, _ := setupPanel(t)
	calls := 0
	p.opt.Diagnostics = func(ctx context.Context, cfg config.Config) diagnostics.Snapshot {
		calls++
		if cfg.Database != "current-active.db" || cfg.DryRun {
			t.Error("diagnostics used startup configuration")
		}
		return diagnostics.Snapshot{Version: "v0.8.11", Telegram: diagnostics.Telegram{Storage: diagnostics.Storage{Error: "unavailable"}}, Webhook: diagnostics.Storage{Error: "unavailable"}}
	}
	p.mu.Lock()
	p.cfg.Database = "current-active.db"
	p.cfg.DryRun = false
	p.mu.Unlock()
	if w := request(p, "GET", "/api/diagnostics", "", nil, ""); w.Code != 401 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unauthenticated diagnostics: %d %s", w.Code, w.Body)
	}
	cookie, csrf := login(t, p)
	r := httptest.NewRequest("GET", "https://127.0.0.1:18443/api/diagnostics", nil)
	r.AddCookie(cookie)
	r.Header.Set("Origin", "https://evil.invalid")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 403 || calls != 0 {
		t.Fatal("cross-origin diagnostics invoked callback")
	}
	w = request(p, "GET", "/api/diagnostics?path=/private/secret.db", "", cookie, "")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || calls != 1 {
		t.Fatalf("diagnostics route: %d %s calls=%d", w.Code, w.Body, calls)
	}
	var doc diagnostics.Snapshot
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Version != "v0.8.11" || doc.Telegram.Available || doc.Telegram.Counts != nil || strings.Contains(w.Body.String(), "secret.db") {
		t.Fatalf("unsafe response: %s", w.Body)
	}
	if w = request(p, "POST", "/api/diagnostics", "{}", cookie, csrf); w.Code == 200 || calls != 1 {
		t.Fatal("POST diagnostics permitted")
	}
	p.opt.Diagnostics = nil
	if w = request(p, "GET", "/api/diagnostics", "", cookie, ""); w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing callback did not fail safely")
	}
}
