package webpanel

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"marketwatch/internal/config"
	"marketwatch/internal/diagnostics"
)

func transportStatusFixture() any {
	return map[string]any{
		"config_revision": uint64(9007199254740993),
		"last_results":    []any{map[string]any{"symbol": "BTCUSDT", "price": json.RawMessage("12345.67890123456789"), "detail": strings.Repeat("synthetic-quote-", 400)}},
		"watch_quotes":    []any{}, "recent_events": nil,
	}
}

func transportRequest(p *Panel, method, path, body string, cookie *http.Cookie, csrf string, headers http.Header) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://127.0.0.1:18443"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	for key, values := range headers {
		r.Header[key] = append([]string(nil), values...)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if csrf != "" {
		r.Header.Set("X-CSRF-Token", csrf)
	}
	w := httptest.NewRecorder()
	// Exercise preservation rather than assuming our handler owns all Vary fields.
	w.Header().Add("Vary", "Origin")
	p.ServeHTTP(w, r)
	return w
}

func assertTransportHeaders(t *testing.T, w *httptest.ResponseRecorder, contentType string) {
	t.Helper()
	if got := w.Header().Get("Content-Length"); got != strconv.Itoa(w.Body.Len()) {
		t.Errorf("Content-Length = %q; wire bytes = %d", got, w.Body.Len())
	}
	if got := w.Header().Get("Content-Type"); got != contentType {
		t.Errorf("Content-Type = %q; want %q", got, contentType)
	}
	for _, name := range []string{"Cache-Control", "X-Content-Type-Options", "Referrer-Policy", "X-Frame-Options", "Content-Security-Policy"} {
		if w.Header().Get(name) == "" {
			t.Errorf("security header %s missing", name)
		}
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Error("no-store was changed")
	}
	assertVary(t, w.Header(), "Origin", "Accept-Encoding")
}

func assertVary(t *testing.T, h http.Header, names ...string) {
	t.Helper()
	counts := map[string]int{}
	for _, value := range h.Values("Vary") {
		for _, token := range strings.Split(value, ",") {
			counts[strings.ToLower(strings.TrimSpace(token))]++
		}
	}
	for _, name := range names {
		if counts[strings.ToLower(name)] != 1 {
			t.Errorf("Vary %s count != 1: %v", name, h.Values("Vary"))
		}
	}
}

func transportBody(t *testing.T, w *httptest.ResponseRecorder) []byte {
	t.Helper()
	if w.Header().Get("Content-Encoding") == "" {
		return w.Body.Bytes()
	}
	if w.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("unexpected Content-Encoding %q", w.Header().Get("Content-Encoding"))
	}
	reader, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRepairReplyNonfiniteReturnsErrorNotEmptySuccess(t *testing.T) {
	w := httptest.NewRecorder()
	reply(w, 200, map[string]float64{"bad": math.NaN()})
	if w.Code != 500 || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("nonfinite got status%d body=%q", w.Code, w.Body.String())
	}
}

type failingStatusJSON struct{}

func (failingStatusJSON) MarshalJSON() ([]byte, error) {
	return nil, errors.New("SYNTHETIC-PRIVATE-ENCODING-ERROR")
}

func TestStatusTransportSupportsAnyAndEncodingErrors(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, _ := login(t, p)
	for _, tc := range []struct {
		name  string
		value any
		bad   bool
	}{
		{name: "nil"},
		{name: "typed-nil", value: (*struct{})(nil)},
		{name: "string", value: "symbols must remain a string"},
		{name: "array", value: []any{map[string]any{"price": 1}}},
		{name: "ordinary", value: transportStatusFixture()},
		{name: "custom-error", value: failingStatusJSON{}, bad: true},
		{name: "nan", value: map[string]any{"value": math.NaN()}, bad: true},
		{name: "invalid-raw", value: json.RawMessage(`{"broken":`), bad: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p.opt.Status = func(context.Context) any { return tc.value }
			w := transportRequest(p, "GET", "/api/status", "", cookie, "", http.Header{
				"Accept-Encoding": {"gzip"},
			})
			if tc.bad {
				if w.Code != http.StatusInternalServerError || w.Header().Get("Content-Encoding") != "" {
					t.Fatalf("encoding error must be uncompressed 500: %d %v", w.Code, w.Header())
				}
				if strings.Contains(w.Body.String(), "SYNTHETIC-PRIVATE") || !json.Valid(w.Body.Bytes()) {
					t.Fatal("unsafe encoding error response")
				}
				return
			}
			if w.Code != http.StatusOK {
				t.Fatalf("status %d: %s", w.Code, w.Body.String())
			}
			data := transportBody(t, w)
			want, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(data, append(want, '\n')) {
				t.Errorf("got %s; want %s", data, want)
			}
			assertTransportHeaders(t, w, "application/json; charset=utf-8")
		})
	}
}

func TestStatusGzipNegotiation(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, _ := login(t, p)
	p.opt.Status = func(context.Context) any { return transportStatusFixture() }
	for _, tc := range []struct {
		name   string
		values []string
		gzip   bool
	}{
		{name: "absent"},
		{name: "identity", values: []string{"identity"}},
		{name: "br-only", values: []string{"br"}},
		{name: "gzip", values: []string{"gzip"}, gzip: true},
		{name: "mixed", values: []string{"br, gzip; q=0.5"}, gzip: true},
		{name: "case", values: []string{"GZip; Q=1.000"}, gzip: true},
		{name: "zero", values: []string{"gzip;q=0"}},
		{name: "zero-decimal", values: []string{"gzip; q=0.000"}},
		{name: "zero-overrides-star", values: []string{"*;q=1, gzip;q=0"}},
		{name: "star", values: []string{"*;q=0.5"}, gzip: true},
		{name: "star-zero", values: []string{"*;q=0"}},
		{name: "multiple-lines", values: []string{"br", "gzip;q=0.8"}, gzip: true},
		{name: "duplicate-zero", values: []string{"gzip", "gzip;q=0"}},
		{name: "malformed-q", values: []string{"gzip;q=oops"}},
		{name: "negative-q", values: []string{"gzip;q=-1"}},
		{name: "large-q", values: []string{"gzip;q=2"}},
		{name: "nan-q", values: []string{"gzip;q=NaN"}},
		{name: "fake-token", values: []string{"notgzip"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := transportRequest(p, "GET", "/api/status", "", cookie, "", http.Header{"Accept-Encoding": tc.values})
			if w.Code != http.StatusOK {
				t.Fatal(w.Code)
			}
			if got := w.Header().Get("Content-Encoding") == "gzip"; got != tc.gzip {
				t.Errorf("gzip = %v; want %v for %v", got, tc.gzip, tc.values)
			}
			want, err := json.Marshal(transportStatusFixture())
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(transportBody(t, w), append(want, '\n')) {
				t.Error("negotiation corrupted the original full status")
			}
			assertTransportHeaders(t, w, "application/json; charset=utf-8")
		})
	}
}

func TestPanelLogoServedAsPNG(t *testing.T) {
	p, _ := setupPanel(t)
	w := transportRequest(p, "GET", logoPath, "", nil, "", http.Header{"Accept-Encoding": {"gzip"}})
	if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), logoPNG) {
		t.Fatal("logo must be served directly as PNG")
	}
	assertTransportHeaders(t, w, "image/png")
}

func TestAssetGzipMatchesEmbeddedBytes(t *testing.T) {
	p, _ := setupPanel(t)
	for _, tc := range []struct {
		path, name, contentType string
	}{
		{"/", "assets/index.html", "text/html; charset=utf-8"},
		{"/app.js", "assets/app.js", "text/javascript; charset=utf-8"},
		{"/assets/app.js", "assets/app.js", "text/javascript; charset=utf-8"},
		{"/app.css", "assets/app.css", "text/css; charset=utf-8"},
		{"/assets/app.css", "assets/app.css", "text/css; charset=utf-8"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			want, err := os.ReadFile(tc.name)
			if err != nil {
				t.Fatal(err)
			}
			for _, encoding := range []string{"", "identity", "gzip;q=0", "gzip"} {
				w := transportRequest(p, "GET", tc.path, "", nil, "", http.Header{"Accept-Encoding": {encoding}})
				if w.Code != http.StatusOK {
					t.Fatal(w.Code)
				}
				if got := w.Header().Get("Content-Encoding") == "gzip"; got != (encoding == "gzip") {
					t.Errorf("encoding %q: incorrect gzip selection", encoding)
				}
				if !bytes.Equal(transportBody(t, w), want) {
					t.Errorf("encoding %q: asset differs from embed", encoding)
				}
				assertTransportHeaders(t, w, tc.contentType)
			}
		})
	}
}

func TestTransportNeverCompressesSensitiveRoutesOrErrors(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	p.opt.Diagnostics = func(context.Context, config.Config) diagnostics.Snapshot { return diagnostics.Snapshot{} }
	for _, tc := range []struct {
		name, method, path, body, token string
		cookie                          *http.Cookie
		status                          int
	}{
		{name: "login-success", method: "POST", path: "/api/login", body: `{"username":"admin","password":"a-strong-test-password"}`, status: 200},
		{name: "login-error", method: "POST", path: "/api/login", body: `{}`, status: 401},
		{name: "session-token", method: "GET", path: "/api/session", cookie: cookie, status: 200},
		{name: "settings", method: "GET", path: "/api/settings", cookie: cookie, status: 200},
		{name: "diagnostics", method: "GET", path: "/api/diagnostics", cookie: cookie, status: 200},
		{name: "write-validation-error", method: "POST", path: "/api/settings", body: `{}`, cookie: cookie, token: csrf, status: 409},
		{name: "status-unauthorized", method: "GET", path: "/api/status", status: 401},
		{name: "status-post", method: "POST", path: "/api/status", cookie: cookie, token: csrf, status: 404},
		{name: "asset-post", method: "POST", path: "/app.js", status: 404},
		{name: "missing-api", method: "GET", path: "/api/not-found", cookie: cookie, status: 404},
		{name: "missing-asset", method: "GET", path: "/not-found", status: 404},
		{name: "method-error", method: "HEAD", path: "/app.js", status: 405},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := transportRequest(p, tc.method, tc.path, tc.body, tc.cookie, tc.token, http.Header{"Accept-Encoding": {"gzip"}})
			if w.Code != tc.status {
				t.Fatalf("status %d; want %d: %s", w.Code, tc.status, w.Body.String())
			}
			if w.Header().Get("Content-Encoding") != "" {
				t.Fatal("sensitive/error response was compressed")
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("no-store missing")
			}
		})
	}
	// A successful write remains uncompressed and still persists normally.
	settings := request(p, "GET", "/api/settings", "", cookie, "")
	w := transportRequest(p, "POST", "/api/settings", settings.Body.String(), cookie, csrf, http.Header{"Accept-Encoding": {"gzip"}})
	if w.Code != 200 || w.Header().Get("Content-Encoding") != "" {
		t.Fatalf("settings write changed: %d %v %s", w.Code, w.Header(), w.Body.String())
	}
}

type failedTransportWriter struct {
	header            http.Header
	writes, committed int
}

func (w *failedTransportWriter) Header() http.Header { return w.header }
func (w *failedTransportWriter) WriteHeader(int)     { w.committed++ }
func (w *failedTransportWriter) Write([]byte) (int, error) {
	w.writes++
	return 0, errors.New("synthetic disconnect")
}

func TestTransportWriteFailureDoesNotWriteFallback(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, _ := login(t, p)
	p.opt.Status = func(context.Context) any { return transportStatusFixture() }
	for _, path := range []string{"/api/status", "/app.js"} {
		r := httptest.NewRequest("GET", "https://127.0.0.1:18443"+path, nil)
		r.AddCookie(cookie)
		r.Header.Set("Accept-Encoding", "gzip")
		w := &failedTransportWriter{header: http.Header{}}
		p.ServeHTTP(w, r)
		if w.committed != 1 || w.writes != 1 {
			t.Errorf("%s: headers committed %d times, body writes %d; must not write fallback after disconnect", path, w.committed, w.writes)
		}
		if w.header.Get("Content-Encoding") != "gzip" {
			t.Errorf("%s: expected gzip before disconnected write", path)
		}
	}
}

func TestTransportVaryPreservesExistingTokens(t *testing.T) {
	for _, tc := range []struct {
		name string
		vary []string
	}{
		{name: "comma-separated", vary: []string{"Origin, accept-encoding", "accept-language"}},
		{name: "wildcard", vary: []string{"*"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			w.Header()["Vary"] = append([]string(nil), tc.vary...)
			r := httptest.NewRequest("GET", "https://127.0.0.1/api/status", nil)
			replyStatus(w, r, nil)
			if got := strings.Join(w.Header().Values("Vary"), "|"); got != strings.Join(tc.vary, "|") {
				t.Errorf("existing Vary changed or duplicated: %q", got)
			}
		})
	}
}

func TestTransportWireSizeEvidence(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, _ := login(t, p)
	p.opt.Status = func(context.Context) any { return transportStatusFixture() }
	for _, path := range []string{"/api/status", "/", "/app.js", "/app.css"} {
		identity := transportRequest(p, "GET", path, "", cookie, "", nil)
		compressed := transportRequest(p, "GET", path, "", cookie, "", http.Header{"Accept-Encoding": {"gzip"}})
		t.Logf("response path=%s identity_bytes=%d gzip_bytes=%d", path, identity.Body.Len(), compressed.Body.Len())
		if compressed.Body.Len() >= identity.Body.Len() {
			t.Errorf("%s: compression did not reduce bytes", path)
		}
	}
}

func TestTransportConcurrentStatusAndAssets(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, _ := login(t, p)
	fixture := transportStatusFixture()
	p.opt.Status = func(context.Context) any { return fixture }
	full, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 12 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			path := "/api/status"
			headers := http.Header{"Accept-Encoding": {"gzip"}}
			if i%2 == 1 {
				path = "/app.js"
			}
			w := transportRequest(p, "GET", path, "", cookie, "", headers)
			if w.Code != 200 || w.Header().Get("Content-Encoding") != "gzip" {
				t.Errorf("request %d failed: %d %v", i, w.Code, w.Header())
				return
			}
			data := transportBody(t, w)
			if i%2 == 0 && !bytes.Equal(data, append(append([]byte(nil), full...), '\n')) {
				t.Errorf("concurrent status request %d changed", i)
			}
		}(i)
	}
	wg.Wait()
	after, err := json.Marshal(fixture)
	if err != nil || !bytes.Equal(full, after) {
		t.Fatal("concurrent encoding changed shared input")
	}
}

func TestWatchOnlyAPIs(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	for _, path := range []string{"/api/extreme-settings", "/api/stock-extreme-symbols", "/api/spot-extreme-symbols", "/api/equation-events", "/api/binance-stocks-catalog"} {
		for _, method := range []string{"GET", "POST"} {
			w := request(p, method, path, "{}", cookie, csrf)
			if w.Code != http.StatusNotFound {
				t.Errorf("%s %s: %d", method, path, w.Code)
			}
		}
	}
	w := request(p, "GET", "/api/settings", "", cookie, "")
	if w.Code != http.StatusOK || bytes.Contains(w.Body.Bytes(), []byte("extreme")) {
		t.Errorf("unexpected settings, status %d", w.Code)
	}
}
