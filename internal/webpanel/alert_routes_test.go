package webpanel

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSymbolAlertRoutesRequireAuthenticationCSRFAndSameOrigin(t *testing.T) {
	p := setupSymbolPanel(t)
	cookie, csrf := login(t, p)
	for _, path := range []string{"/api/webhooks", "/api/symbol-alerts", "/api/alert-batch", "/api/telegram", "/api/telegram/test"} {
		if w := request(p, "POST", path, `{}`, nil, csrf); w.Code != 401 {
			t.Fatalf("%s auth=%d", path, w.Code)
		}
		if w := request(p, "POST", path, `{}`, cookie, "wrong"); w.Code != 403 {
			t.Fatalf("%s csrf=%d", path, w.Code)
		}
		r := httptest.NewRequest("POST", "https://127.0.0.1:18443"+path, strings.NewReader(`{}`))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("Origin", "https://evil.invalid")
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != 403 {
			t.Fatalf("%s cross-origin=%d", path, w.Code)
		}
		if w := request(p, "GET", path, "", cookie, ""); w.Code != 404 {
			t.Fatalf("%s method=%d", path, w.Code)
		}
	}
	for _, query := range []string{"", "?webhook_id=unknown"} {
		if w := request(p, "GET", "/api/webhook/status"+query, "", cookie, ""); w.Code != 400 {
			t.Fatalf("modern status %s=%d %s", query, w.Code, w.Body.String())
		}
	}
}

func TestSymbolAlertRoutesSaveReadbackAndRejectStaleRevision(t *testing.T) {
	p := setupSymbolPanel(t)
	cookie, csrf := login(t, p)
	original := p.revision
	hooks := string(mustJSON(map[string]any{"revision": original, "webhooks": []any{map[string]any{"id": "desk", "name": "Desk", "url": "https://example.invalid/PRIVATE?key=SECRET", "headers": map[string]string{"Authorization": "Bearer SECRET"}}}}))
	if w := request(p, "POST", "/api/webhooks", hooks, cookie, csrf); w.Code != 200 {
		t.Fatalf("hooks=%d %s", w.Code, w.Body.String())
	}
	if w := request(p, "POST", "/api/webhooks", hooks, cookie, csrf); w.Code != 409 {
		t.Fatal("stale webhook write accepted")
	}
	body := alertFixtureBody(p, "binance", "BTCUSDT", "desk")
	if w := request(p, "POST", "/api/symbol-alerts", body, cookie, csrf); w.Code != 200 {
		t.Fatalf("alerts=%d %s", w.Code, w.Body.String())
	}
	if w := request(p, "POST", "/api/symbol-alerts", body, cookie, csrf); w.Code != 409 {
		t.Fatal("stale alert write accepted")
	}
	w := request(p, "GET", "/api/settings", "", cookie, "")
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var doc struct {
		Revision string            `json:"revision"`
		Alerts   []SymbolAlertForm `json:"alerts"`
		Webhooks []WebhookForm     `json:"webhooks"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Revision != p.revision || len(doc.Alerts) != 1 || doc.Alerts[0].Symbol != "BTCUSDT" || len(doc.Webhooks) != 1 || !doc.Webhooks[0].Configured || !doc.Webhooks[0].HeadersConfigured {
		t.Fatalf("bad readback: %s", w.Body.String())
	}
	for _, secret := range []string{"PRIVATE", "SECRET", "example.invalid", "MARKET_WEBHOOK_", "url_env", "headers_env"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("GET leaked credential")
		}
	}
	status := request(p, "GET", "/api/webhook/status?webhook_id=desk", "", cookie, "")
	var result map[string]any
	_ = json.Unmarshal(status.Body.Bytes(), &result)
	if status.Code != 200 || result["webhook_id"] != "desk" || result["configured"] != true {
		t.Fatalf("status=%d %s", status.Code, status.Body.String())
	}
}
