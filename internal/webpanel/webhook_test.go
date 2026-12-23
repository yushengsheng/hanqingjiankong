package webpanel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func manualStatus(t *testing.T, p *Panel, cookie *http.Cookie) map[string]any {
	t.Helper()
	w := request(p, "GET", "/api/webhook/status?webhook_id=default", "", cookie, "")
	if w.Code != 200 {
		t.Fatalf("status: got %d: %s", w.Code, w.Body.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	return doc
}

func manualBody(revision, id string) string {
	return string(mustJSON(map[string]any{"revision": revision, "request_id": id, "confirm": true, "webhook_id": "default"}))
}

func TestManualWebhookRejectsUnsafeRequests(t *testing.T) {
	p, _ := setupPanel(t)
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) }))
	defer receiver.Close()
	p.cfg.Webhook.AllowHTTP = true
	p.secrets[p.cfg.Endpoints[0].URLEnv] = receiver.URL
	cookie, csrf := login(t, p)
	body := manualBody(p.revision, "validation-test")
	for _, tc := range []struct {
		name, body, token string
		cookie            *http.Cookie
		want              int
	}{
		{"authentication", body, csrf, nil, 401},
		{"csrf", body, "wrong", cookie, 403},
		{"confirm", strings.Replace(body, `"confirm":true`, `"confirm":false`, 1), csrf, cookie, 400},
		{"missing-confirm", `{"revision":"` + p.revision + `","request_id":"a"}`, csrf, cookie, 400},
		{"revision", manualBody("stale", "validation-test"), csrf, cookie, 409},
		{"override", strings.TrimSuffix(body, "}") + `,"url":"` + receiver.URL + `"}`, csrf, cookie, 400},
		{"empty-id", manualBody(p.revision, ""), csrf, cookie, 400},
		{"huge-id", manualBody(p.revision, strings.Repeat("a", 129)), csrf, cookie, 400},
		{"invalid-id", manualBody(p.revision, "has whitespace"), csrf, cookie, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := request(p, "POST", "/api/webhook/test", tc.body, tc.cookie, tc.token)
			if w.Code != tc.want {
				t.Fatalf("got %d want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
	for _, tc := range []struct {
		target, origin, site string
		want                 int
	}{
		{"https://127.0.0.1:18443", "https://evil.invalid", "", 403},
		{"https://127.0.0.1:18443", "", "cross-site", 403},
		{"http://127.0.0.1:18443", "", "", 400},
	} {
		r := httptest.NewRequest("POST", tc.target+"/api/webhook/test", strings.NewReader(body))
		r.AddCookie(cookie)
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-CSRF-Token", csrf)
		r.Header.Set("Origin", tc.origin)
		r.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("origin/HTTPS got %d want %d", w.Code, tc.want)
		}
	}
	p.secrets[p.cfg.Endpoints[0].URLEnv] = ""
	if w := request(p, "POST", "/api/webhook/test", body, cookie, csrf); w.Code != 400 {
		t.Fatalf("unconfigured=%d: %s", w.Code, w.Body.String())
	}
	if calls.Load() != 0 {
		t.Fatal("validation sent a request")
	}
	if manualStatus(t, p, cookie)["last_test"] != nil {
		t.Fatal("validation created a test")
	}
}

func TestManualWebhookSendsSavedFixtureWithoutChangingState(t *testing.T) {
	p, _ := setupPanel(t)
	received := make(chan map[string]any, 1)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var event map[string]any
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Error(err)
		}
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer FIXTURE-ONLY" || r.Header.Get("Idempotency-Key") != event["event_id"] || r.Header.Get("X-Market-Watch-Event-ID") != event["event_id"] {
			t.Error("saved headers or event identity not used")
		}
		received <- event
		w.WriteHeader(202)
	}))
	defer receiver.Close()
	p.cfg.DryRun = true
	p.cfg.Webhook.AllowHTTP = true
	p.secrets[p.cfg.Endpoints[0].URLEnv] = receiver.URL + "/PRIVATE?token=SECRET"
	p.secrets[p.cfg.Endpoints[0].HeadersEnv] = `{"Authorization":"Bearer FIXTURE-ONLY"}`
	cookie, csrf := login(t, p)
	// Create a saved baseline through the ordinary API, then prohibit Apply.
	settings := request(p, "GET", "/api/settings", "", cookie, "")
	if w := request(p, "POST", "/api/settings", settings.Body.String(), cookie, csrf); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	before, err := os.ReadFile(p.opt.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	oldSettings := request(p, "GET", "/api/settings", "", cookie, "").Body.String()
	p.opt.Apply = func(_ config.Config, _ map[string]string, _ func() error) error {
		t.Error("manual test must not apply config or touch runtime/outbox")
		return nil
	}
	w := request(p, "POST", "/api/webhook/test", manualBody(p.revision, "first-test"), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("send: got %d: %s", w.Code, w.Body.String())
	}
	var result map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["status"] != "accepted" || result["request_id"] != "first-test" || result["revision"] != p.revision || result["event_id"] == "" || result["finished_at"] == nil {
		t.Fatalf("result: %#v", result)
	}
	if _, ok := result["http_status"]; ok {
		t.Fatal("sender provides no success status; do not invent one")
	}
	if !strings.Contains(result["message"].(string), "HTTP") || !strings.Contains(result["message"].(string), "电话") {
		t.Fatal("acceptance message must not claim telephone delivery")
	}
	event := <-received
	if event["test"] != true || event["rule_id"] != "manual-webhook-test" || event["market"] != "test" || event["symbol"] != "TEST" || event["direction"] != "test" || event["window"] != "0s" || !strings.Contains(event["message"].(string), "人工测试") {
		t.Fatalf("test payload: %#v", event)
	}
	for _, key := range []string{"price", "anchor_price", "threshold_percent", "change_percent"} {
		if event[key] != float64(0) {
			t.Fatalf("fake price: %s=%v", key, event[key])
		}
	}
	created, err := time.Parse(time.RFC3339Nano, event["created_at"].(string))
	if err != nil {
		t.Fatal(err)
	}
	expiry, err := time.Parse(time.RFC3339Nano, event["expires_at"].(string))
	if err != nil || !expiry.After(time.Now()) || expiry.Sub(created) > 5*time.Minute {
		t.Fatal("invalid test expiry")
	}
	doc := manualStatus(t, p, cookie)
	if !reflect.DeepEqual(doc["last_test"], result) || doc["dry_run"] != true {
		t.Fatalf("status readback: %#v", doc)
	}
	if got := request(p, "GET", "/api/settings", "", cookie, "").Body.String(); got != oldSettings {
		t.Fatal("manual test changed settings")
	}
	after, err := os.ReadFile(p.opt.StatePath)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("manual test changed saved bytes")
	}
}

func TestManualWebhookSingleAttemptIdempotencyAndCooldown(t *testing.T) {
	p, _ := setupPanel(t)
	started, release := make(chan struct{}, 1), make(chan struct{})
	defer close(release)
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer SNAPSHOT-ORIGINAL" {
			t.Error("inflight request did not preserve saved credentials")
		}
		calls.Add(1)
		started <- struct{}{}
		<-release
		w.WriteHeader(204)
	}))
	// release the receiver before httptest.Close even on an assertion failure.
	t.Cleanup(receiver.Close)
	p.cfg.Webhook.AllowHTTP = true
	p.secrets[p.cfg.Endpoints[0].URLEnv] = receiver.URL
	p.secrets[p.cfg.Endpoints[0].HeadersEnv] = `{"Authorization":"Bearer SNAPSHOT-ORIGINAL"}`
	cookie, csrf := login(t, p)
	body := manualBody(p.revision, "single-test")
	original := make(chan *httptest.ResponseRecorder, 1)
	go func() { original <- request(p, "POST", "/api/webhook/test", body, cookie, csrf) }()
	select {
	case <-started:
	case w := <-original:
		t.Fatalf("test never reached receiver: %d %s", w.Code, w.Body.String())
	case <-time.After(time.Second):
		t.Fatal("receiver not reached")
	}
	statusRead := make(chan *httptest.ResponseRecorder, 1)
	go func() { statusRead <- request(p, "GET", "/api/webhook/status?webhook_id=default", "", cookie, "") }()
	var status map[string]any
	select {
	case w := <-statusRead:
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("network held Panel.mu")
	}
	sending := status["last_test"].(map[string]any)
	if sending["status"] != "sending" || sending["finished_at"] != nil {
		t.Fatalf("not sending: %#v", sending)
	}
	duplicate := request(p, "POST", "/api/webhook/test", body, cookie, csrf)
	var duplicateResult map[string]any
	json.Unmarshal(duplicate.Body.Bytes(), &duplicateResult)
	if duplicate.Code != 200 || !reflect.DeepEqual(duplicateResult, sending) {
		t.Fatalf("inflight duplicate must read same event, got %d %s", duplicate.Code, duplicate.Body.String())
	}
	// Even after the cooldown deadline, an in-flight request occupies the slot.
	p.mu.Lock()
	p.webhookTestUntil = time.Now().Add(-time.Second)
	p.mu.Unlock()
	if w := request(p, "POST", "/api/webhook/test", manualBody(p.revision, "other-test"), cookie, csrf); w.Code != 429 {
		t.Fatalf("concurrent test: %d %s", w.Code, w.Body.String())
	}
	p.mu.Lock()
	p.webhookTestUntil = time.Now().Add(time.Minute)
	p.mu.Unlock()
	if w := request(p, "POST", "/api/webhook/test", manualBody("different", "single-test"), cookie, csrf); w.Code != 409 {
		t.Fatal("same id with different revision accepted")
	}
	// A save must not wait for network, and must not alter the in-flight snapshot.
	settings := request(p, "GET", "/api/settings", "", cookie, "")
	var form map[string]any
	json.Unmarshal(settings.Body.Bytes(), &form)
	form["dry_run"] = true
	form["poll_interval"] = "15s"
	if w := request(p, "POST", "/api/settings", string(mustJSON(form)), cookie, csrf); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if p.revision == sending["revision"] {
		t.Fatal("fixture failed to change revision")
	}
	release <- struct{}{}
	var finished *httptest.ResponseRecorder
	select {
	case finished = <-original:
	case <-time.After(time.Second):
		t.Fatal("send failed to finish")
	}
	if finished.Code != 200 {
		t.Fatal(finished.Body.String())
	}
	again := request(p, "POST", "/api/webhook/test", body, cookie, csrf)
	if again.Code != 200 || again.Body.String() != finished.Body.String() {
		t.Fatalf("completed duplicate changed event: %d %s", again.Code, again.Body.String())
	}
	if w := request(p, "POST", "/api/webhook/test", manualBody(p.revision, "cooldown-test"), cookie, csrf); w.Code != 429 {
		t.Fatalf("cooldown: %d %s", w.Code, w.Body.String())
	}
	status = manualStatus(t, p, cookie)
	last := status["last_test"].(map[string]any)
	if status["configured"] != true || last["revision"] == status["revision"] || last["event_id"] != sending["event_id"] {
		t.Fatal("configuration change lost historical test attribution")
	}
	if seconds := status["cooldown_seconds"].(float64); seconds <= 0 || seconds > 60 {
		t.Fatalf("cooldown missing: %v", seconds)
	}
	if calls.Load() != 1 {
		t.Fatalf("sent %d attempts", calls.Load())
	}
}

func TestManualWebhookRejectedResponseIsSafeAndNotRetried(t *testing.T) {
	p, _ := setupPanel(t)
	var calls, redirected atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer target.Close()
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.Header().Set("Location", target.URL)
		w.WriteHeader(307)
		_, _ = w.Write([]byte("REMOTE-PRIVATE-BODY"))
	}))
	defer receiver.Close()
	p.cfg.Webhook.AllowHTTP = true
	p.secrets[p.cfg.Endpoints[0].URLEnv] = receiver.URL + "/PRIVATE?token=SECRET"
	cookie, csrf := login(t, p)
	body := manualBody(p.revision, "reject-test")
	w := request(p, "POST", "/api/webhook/test", body, cookie, csrf)
	var result map[string]any
	json.Unmarshal(w.Body.Bytes(), &result)
	if w.Code != 200 || result["status"] != "rejected" || result["http_status"] != float64(307) {
		t.Fatalf("rejected result: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "PRIVATE") || strings.Contains(w.Body.String(), receiver.URL) || strings.Contains(w.Body.String(), "SECRET") {
		t.Fatal("leaked remote content or URL")
	}
	again := request(p, "POST", "/api/webhook/test", body, cookie, csrf)
	if again.Body.String() != w.Body.String() || calls.Load() != 1 || redirected.Load() != 0 {
		t.Fatal("rejected test retried or followed redirect")
	}
}

func TestManualWebhookCacheIsBounded(t *testing.T) {
	p, _ := setupPanel(t)
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1); w.WriteHeader(204) }))
	defer receiver.Close()
	p.cfg.Webhook.AllowHTTP = true
	p.secrets[p.cfg.Endpoints[0].URLEnv] = receiver.URL
	cookie, csrf := login(t, p)
	seen := map[string]bool{}
	for i := 0; i < 35; i++ {
		p.mu.Lock()
		p.webhookTestUntil = time.Now().Add(-time.Second)
		p.mu.Unlock()
		w := request(p, "POST", "/api/webhook/test", manualBody(p.revision, fmt.Sprintf("cache-%d", i)), cookie, csrf)
		if w.Code != 200 {
			t.Fatalf("test %d: %s", i, w.Body.String())
		}
		var result map[string]any
		json.Unmarshal(w.Body.Bytes(), &result)
		id := result["event_id"].(string)
		if seen[id] {
			t.Fatal("event identity reused")
		}
		seen[id] = true
	}
	if len(p.webhookTests) != 32 || len(p.webhookTestOrder) != 32 {
		t.Fatalf("unbounded cache: results=%d order=%d", len(p.webhookTests), len(p.webhookTestOrder))
	}
	if _, exists := p.webhookTests["cache-0"]; exists {
		t.Fatal("oldest entry not evicted")
	}
	if calls.Load() != 35 {
		t.Fatalf("unexpected send count: %d", calls.Load())
	}
}

func TestManualWebhookTimeoutIsUnknownWithoutRetry(t *testing.T) {
	p, _ := setupPanel(t)
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(100 * time.Millisecond)
		w.WriteHeader(204)
	}))
	defer receiver.Close()
	p.cfg.Webhook.AllowHTTP = true
	p.cfg.Webhook.Timeout = 25 * time.Millisecond
	p.secrets[p.cfg.Endpoints[0].URLEnv] = receiver.URL + "/PRIVATE?token=SECRET"
	cookie, csrf := login(t, p)
	body := manualBody(p.revision, "timeout-test")
	w := request(p, "POST", "/api/webhook/test", body, cookie, csrf)
	var result map[string]any
	json.Unmarshal(w.Body.Bytes(), &result)
	if w.Code != 200 || result["status"] != "unknown" || result["http_status"] != nil || !strings.Contains(result["message"].(string), "可能已送达") {
		t.Fatalf("timeout: %d %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "PRIVATE") || strings.Contains(w.Body.String(), receiver.URL) {
		t.Fatal("unsafe network error")
	}
	if again := request(p, "POST", "/api/webhook/test", body, cookie, csrf); again.Body.String() != w.Body.String() {
		t.Fatal("unknown result retried")
	}
	if calls.Load() != 1 {
		t.Fatal("timeout retried")
	}
}

func TestManualWebhookOptionalFieldsDoNotChangeOrdinaryAlerts(t *testing.T) {
	payload, err := json.Marshal(model.Event{ID: "ordinary-alert"})
	if err != nil {
		t.Fatal(err)
	}
	var ordinary map[string]any
	if err := json.Unmarshal(payload, &ordinary); err != nil {
		t.Fatal(err)
	}
	if _, ok := ordinary["test"]; ok {
		t.Fatal("ordinary alert acquired test flag")
	}
	if _, ok := ordinary["message"]; ok {
		t.Fatal("ordinary alert acquired manual-test message")
	}
}

func TestManualWebhookSavedCredentialValidation(t *testing.T) {
	p, _ := setupPanel(t)
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer receiver.Close()
	p.secrets[p.cfg.Endpoints[0].URLEnv] = receiver.URL
	cookie, csrf := login(t, p)
	for _, tc := range []struct {
		name, headers string
		allowHTTP     bool
	}{
		{"HTTP not explicitly enabled", "", false},
		{"invalid header JSON", "PRIVATE-INVALID-JSON", true},
		{"reserved headers", `{"Host":"PRIVATE"}`, true},
		{"header injection", `{"Authorization":"PRIVATE\r\nInjected: value"}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p.cfg.Webhook.AllowHTTP = tc.allowHTTP
			p.secrets[p.cfg.Endpoints[0].HeadersEnv] = tc.headers
			w := request(p, "POST", "/api/webhook/test", manualBody(p.revision, "credential-test"), cookie, csrf)
			if w.Code != 400 || strings.Contains(w.Body.String(), "PRIVATE") || strings.Contains(w.Body.String(), receiver.URL) {
				t.Fatalf("unsafe credential result: %d %s", w.Code, w.Body.String())
			}
		})
	}
	if calls.Load() != 0 || manualStatus(t, p, cookie)["last_test"] != nil {
		t.Fatal("invalid saved credentials produced a send")
	}
}

func TestManualWebhookStatus(t *testing.T) {
	p, _ := setupPanel(t)
	p.secrets[p.cfg.Endpoints[0].URLEnv] = ""
	p.cfg.DryRun = true
	cookie, _ := login(t, p)
	if w := request(p, "GET", "/api/webhook/status?webhook_id=default", "", nil, ""); w.Code != 401 {
		t.Fatalf("unauthenticated status=%d", w.Code)
	}
	doc := manualStatus(t, p, cookie)
	if len(doc) != 6 || doc["configured"] != false || doc["dry_run"] != true || doc["revision"] != p.revision || doc["last_test"] != nil || doc["cooldown_seconds"] != float64(0) {
		t.Fatalf("unexpected status: %#v", doc)
	}
	p.secrets[p.cfg.Endpoints[0].URLEnv] = "https://example.invalid/PRIVATE-ADDRESS?key=SECRET"
	p.cfg.DryRun = false
	doc = manualStatus(t, p, cookie)
	if len(doc) != 6 || doc["configured"] != true || doc["dry_run"] != false {
		t.Fatalf("configured status: %#v", doc)
	}
}
