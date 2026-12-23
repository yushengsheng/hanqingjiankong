package webpanel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marketwatch/internal/config"
)

func TestNamedWebhookStatusIsTargetScopedAndPrivate(t *testing.T) {
	p := setupSymbolPanel(t)
	p.cfg.Endpoints = []config.Endpoint{{ID: "a", Name: "A", URLEnv: "FIXTURE_A", HeadersEnv: "FIXTURE_A_H"}, {ID: "b", Name: "B", URLEnv: "FIXTURE_B", HeadersEnv: "FIXTURE_B_H"}}
	p.secrets["FIXTURE_A"] = "https://private.invalid/SECRET"
	p.lastWebhookTest = &webhookTestResult{WebhookID: "b", RequestID: "prior", Status: "accepted"}
	p.webhookTests = map[string]webhookTestResult{"prior": *p.lastWebhookTest}
	doc := p.webhookStatus("a")
	if doc["webhook_id"] != "a" || doc["configured"] != true || doc["last_test"] != (*webhookTestResult)(nil) {
		t.Fatalf("wrong target status: %#v", doc)
	}
	other := p.webhookStatus("b")
	if other["configured"] != false || other["last_test"] == nil {
		t.Fatalf("missing target attribution: %#v", other)
	}
	raw, _ := json.Marshal(doc)
	if strings.Contains(string(raw), "SECRET") || strings.Contains(string(raw), "FIXTURE_") || strings.Contains(string(raw), "private.invalid") {
		t.Fatal("status leaked secrets")
	}
}

func TestNamedManualWebhookDuplicateTargetFieldIsRejectedBeforeSend(t *testing.T) {
	p := setupSymbolPanel(t)
	p.cfg.Webhook.AllowHTTP = true
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) }))
	defer receiver.Close()
	p.cfg.Endpoints = []config.Endpoint{{ID: "a", Name: "A", URLEnv: "FIXTURE_A", HeadersEnv: "FIXTURE_A_H"}}
	p.secrets["FIXTURE_A"] = receiver.URL
	cookie, csrf := login(t, p)
	body := `{"revision":"` + p.revision + `","confirm":true,"request_id":"duplicate-field","webhook_id":"unknown","webhook_id":"a"}`
	w := request(p, "POST", "/api/webhook/test", body, cookie, csrf)
	if w.Code != 400 || calls.Load() != 0 {
		t.Fatalf("duplicate target=%d %s calls=%d", w.Code, w.Body.String(), calls.Load())
	}
}

func TestNamedManualWebhookUsesSavedTargetAndTargetScopedDedupe(t *testing.T) {
	p := setupSymbolPanel(t)
	var a, b atomic.Int32
	one := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.Add(1); w.WriteHeader(204) }))
	defer one.Close()
	received := make(chan map[string]any, 1)
	two := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b.Add(1)
		if r.Header.Get("Authorization") != "Bearer SAVED-B" {
			t.Error("wrong target headers")
		}
		var event map[string]any
		_ = json.NewDecoder(r.Body).Decode(&event)
		received <- event
		w.WriteHeader(204)
	}))
	defer two.Close()
	p.cfg.Webhook.AllowHTTP = true
	p.cfg.Endpoints = []config.Endpoint{{ID: "a", Name: "A", URLEnv: "FIXTURE_A", HeadersEnv: "FIXTURE_A_H"}, {ID: "b", Name: "B", URLEnv: "FIXTURE_B", HeadersEnv: "FIXTURE_B_H"}}
	p.secrets = map[string]string{"FIXTURE_A": one.URL, "FIXTURE_B": two.URL, "FIXTURE_B_H": `{"Authorization":"Bearer SAVED-B"}`}
	cookie, csrf := login(t, p)
	body := string(mustJSON(map[string]any{"revision": p.revision, "request_id": "named-test", "confirm": true, "webhook_id": "b"}))
	w := request(p, "POST", "/api/webhook/test", body, cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("named test: %d %s", w.Code, w.Body.String())
	}
	var result map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &result)
	if result["webhook_id"] != "b" || result["status"] != "accepted" {
		t.Fatal(w.Body.String())
	}
	event := <-received
	if event["webhook_id"] != "b" || event["test"] != true {
		t.Fatalf("bad event: %#v", event)
	}
	wrong := strings.Replace(body, `"webhook_id":"b"`, `"webhook_id":"a"`, 1)
	if dup := request(p, "POST", "/api/webhook/test", wrong, cookie, csrf); dup.Code != 409 {
		t.Fatalf("cross-target dedupe=%d %s", dup.Code, dup.Body.String())
	}
	if dup := request(p, "POST", "/api/webhook/test", body, cookie, csrf); dup.Code != 200 || dup.Body.String() != w.Body.String() {
		t.Fatal("same-target duplicate changed result")
	}
	if a.Load() != 0 || b.Load() != 1 {
		t.Fatalf("sent a=%d b=%d", a.Load(), b.Load())
	}
	for _, secret := range []string{two.URL, "SAVED-B", "FIXTURE_B"} {
		if strings.Contains(w.Body.String(), secret) {
			t.Fatal("credential leaked")
		}
	}
}

func TestModernManualWebhookRequiresKnownSavedTarget(t *testing.T) {
	p := setupSymbolPanel(t)
	cookie, csrf := login(t, p)
	for _, id := range []string{"", "unknown"} {
		body := string(mustJSON(map[string]any{"revision": p.revision, "request_id": "invalid-target", "confirm": true, "webhook_id": id}))
		if w := request(p, "POST", "/api/webhook/test", body, cookie, csrf); w.Code != 400 {
			t.Fatalf("%q: %d %s", id, w.Code, w.Body.String())
		}
	}
}

func TestNamedManualWebhookRequestContextCancellationIsUnknownNotRetried(t *testing.T) {
	p := setupSymbolPanel(t)
	p.cfg.Webhook.AllowHTTP = true
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) }))
	defer receiver.Close()
	p.cfg.Endpoints = []config.Endpoint{{ID: "a", Name: "A", URLEnv: "FIXTURE_A", HeadersEnv: "FIXTURE_H"}}
	p.secrets["FIXTURE_A"] = receiver.URL
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	body := string(mustJSON(map[string]any{"revision": p.revision, "request_id": "cancelled", "confirm": true, "webhook_id": "a"}))
	r := httptest.NewRequest("POST", "https://127.0.0.1/api/webhook/test", strings.NewReader(body)).WithContext(ctx)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	p.mu.Lock()
	p.manualWebhookTest(w, r)
	p.mu.Unlock()
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"unknown"`) || calls.Load() != 0 {
		t.Fatalf("canceled=%d %s calls=%d", w.Code, w.Body.String(), calls.Load())
	}
	p.mu.Lock()
	p.webhookTestUntil = time.Now().Add(-time.Second)
	p.mu.Unlock()
	cookie, csrf := login(t, p)
	if dup := request(p, "POST", "/api/webhook/test", body, cookie, csrf); dup.Body.String() != w.Body.String() || calls.Load() != 0 {
		t.Fatal("canceled request retried")
	}
}
