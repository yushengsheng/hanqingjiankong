package webpanel

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestBinanceCatalogCredentialRequiresAuthAndIsInitiallyPrivate(t *testing.T) {
	p, _ := setupPanel(t)
	const path = "/api/binance-stocks-catalog"
	if got := request(p, "GET", path, "", nil, ""); got.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated GET status %d", got.Code)
	}
	cookie, csrf := login(t, p)
	w := request(p, "GET", path, "", cookie, "")
	if w.Code != 200 {
		t.Fatalf("authenticated GET status %d", w.Code)
	}
	var status struct {
		Configured bool   `json:"configured"`
		Revision   string `json:"revision"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil || status.Configured || status.Revision == "" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("expected private, unconfigured status with revision")
	}
	input := fmt.Sprintf(`{"revision":%q,"api_key":%q}`, status.Revision, strings.Repeat("A", 64))
	if got := request(p, "POST", path, input, cookie, ""); got.Code != http.StatusForbidden {
		t.Fatalf("missing CSRF status %d", got.Code)
	}
	if got := request(p, "POST", path, `{"revision":"stale","clear":true}`, cookie, csrf); got.Code != http.StatusConflict {
		t.Fatalf("stale revision status %d", got.Code)
	}
	badInputs := []string{
		`{"revision":%q,"api_key":null}`, `{"revision":%q,"api_key":""}`, `{"revision":%q,"api_key":"short"}`,
		`{"revision":%q,"api_key":"short","API_KEY":"other"}`, `{"revision":%q,"clear":true,"clear":false}`,
		`{"revision":%q,"url":"https://example.invalid"}`, `{"revision":%q,"api_secret":"value"}`,
	}
	for _, raw := range badInputs {
		if got := request(p, "POST", path, fmt.Sprintf(raw, status.Revision), cookie, csrf); got.Code != http.StatusBadRequest {
			t.Fatalf("invalid input did not fail: %d", got.Code)
		}
	}
	for _, path := range []string{p.opt.StatePath, p.binanceCatalogPath()} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("credential validation wrote to disk")
		}
	}
}

func TestBinanceCatalogCredentialValidationSaveReplaceAndClear(t *testing.T) {
	p, _ := setupPanel(t)
	const path = "/api/binance-stocks-catalog"
	key := strings.Repeat("B", 64)
	badKey := strings.Repeat("U", 64)
	var calls int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.String() != "/sapi/v1/equity/market/exchangeInfo" || r.Header.Get("X-MBX-APIKEY") == "" {
			t.Error("wrong upstream request")
		}
		if r.Header.Get("X-MBX-APIKEY") == badKey {
			w.WriteHeader(400)
			fmt.Fprintf(w, `{"code":-2015,"msg":%q}`, badKey)
			return
		}
		fmt.Fprint(w, `{"symbols":[{"symbol":"AAPL"},{"symbol":"BRK.B"}],"total":2}`)
	}))
	defer upstream.Close()
	p.binanceCatalogLookup = func(ctx context.Context, key string) (int, error) {
		calls++
		return readBinanceCatalogCount(ctx, upstream.Client(), upstream.URL+"/sapi/v1/equity/market/exchangeInfo", key)
	}
	cookie, csrf := login(t, p)
	settings := request(p, "GET", "/api/settings", "", cookie, "").Body.String()
	status := func() binanceCatalogStatus {
		w := request(p, "GET", path, "", cookie, "")
		var h binanceCatalogStatus
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &h) != nil || strings.Contains(w.Body.String(), `"api_key"`) {
			t.Fatalf("unsafe or invalid readback, code %d", w.Code)
		}
		return h
	}
	save := func(rev, key string) *httptest.ResponseRecorder {
		return request(p, "POST", path, fmt.Sprintf(`{"revision":%q,"api_key":%q}`, rev, key), cookie, csrf)
	}
	initial := status()
	if got := save(initial.Revision, key); got.Code != 200 || strings.Contains(got.Body.String(), key) {
		t.Fatalf("save failed or exposed Key: %d", got.Code)
	}
	saved := status()
	if !saved.Configured || saved.SymbolCount != 2 || saved.CheckedAt == nil || saved.Revision == initial.Revision {
		t.Fatalf("invalid saved status: %+v", saved)
	}
	if loaded, err := loadBinanceCatalogState(p.binanceCatalogPath()); err != nil || loaded.APIKey != key {
		t.Fatal("could not load exact persisted key through the real loader")
	}
	if got := save(initial.Revision, badKey); got.Code != 409 || calls != 1 {
		t.Fatal("stale request reached Binance or was accepted")
	}
	if got := save(saved.Revision, badKey); got.Code != http.StatusFailedDependency || strings.Contains(got.Body.String(), badKey) || status().Revision != saved.Revision {
		t.Fatal("rejected replacement changed the saved state or leaked key")
	}
	if got := request(p, "POST", path, fmt.Sprintf(`{"revision":%q,"clear":true}`, saved.Revision), cookie, csrf); got.Code != 200 {
		t.Fatalf("clear status %d", got.Code)
	}
	if after := status(); after.Configured || after.Revision == saved.Revision || after.SymbolCount != 0 || after.CheckedAt != nil || calls != 2 {
		t.Fatalf("wrong cleared state: %+v", after)
	}
	if original, err := os.ReadFile(p.binanceCatalogPath()); err != nil || strings.Contains(string(original), key) {
		t.Fatal("cleared state file still contains key")
	}
	if request(p, "GET", "/api/settings", "", cookie, "").Body.String() != settings {
		t.Fatal("catalog save changed unrelated settings")
	}
}

func TestBinanceCatalogPreviewIsLimitedToAuthenticatedStatus(t *testing.T) {
	p, _ := setupPanel(t)
	const path = "/api/binance-stocks-catalog"
	cookie, csrf := login(t, p)
	check := func(w *httptest.ResponseRecorder, code int, mask, key string) map[string]json.RawMessage {
		t.Helper()
		if w.Code != code || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("response status %d (want %d), cache control %q", w.Code, code, w.Header().Get("Cache-Control"))
		}
		var doc map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
			t.Fatal("invalid JSON response")
		}
		if doc["api_key"] != nil || doc["api_secret"] != nil || (key != "" && strings.Contains(w.Body.String(), key)) {
			t.Fatal("credential exposed")
		}
		if mask == "" {
			if _, present := doc["api_key_preview"]; present {
				t.Fatal("unexpected preview")
			}
		} else {
			var got string
			if json.Unmarshal(doc["api_key_preview"], &got) != nil || got != mask {
				t.Fatal("expected only the four-character prefix and suffix joined by U+22EF")
			}
		}
		return doc
	}
	initial := check(request(p, "GET", path, "", cookie, ""), 200, "", "")
	var calls int
	p.binanceCatalogLookup = func(context.Context, string) (int, error) { calls++; return 37, nil }
	key := "aB12" + strings.Repeat("midSecretValue", 4) + "CD78"
	first := check(request(p, "POST", path, fmt.Sprintf(`{"revision":%s,"api_key":%q}`, initial["revision"], key), cookie, csrf), 200, "", key)
	read := check(request(p, "GET", path, "", cookie, ""), 200, "aB12⋯CD78", key)
	if string(read["revision"]) != string(first["revision"]) || string(read["symbol_count"]) != "37" || calls != 1 {
		t.Fatal("reading the saved mask must not validate or change the saved directory")
	}
	check(request(p, "GET", path, "", nil, ""), 401, "", key)
	cross := httptest.NewRequest("GET", "https://127.0.0.1:18443"+path, nil)
	cross.AddCookie(cookie)
	cross.Header.Set("Origin", "https://external.invalid")
	forbidden := httptest.NewRecorder()
	p.ServeHTTP(forbidden, cross)
	check(forbidden, 403, "", key)
	for _, other := range []string{"/api/settings", "/api/status", "/api/session"} {
		check(request(p, "GET", other, "", cookie, ""), 200, "", key)
	}
	check(request(p, "POST", path, fmt.Sprintf(`{"revision":%s,"api_key_preview":"aB12⋯CD78"}`, first["revision"]), cookie, csrf), 400, "", key)
	replacement := strings.Repeat("Z9", 32)
	second := check(request(p, "POST", path, fmt.Sprintf(`{"revision":%s,"api_key":%q}`, first["revision"], replacement), cookie, csrf), 200, "", replacement)
	check(request(p, "GET", path, "", cookie, ""), 200, "Z9Z9⋯Z9Z9", replacement)
	check(request(p, "POST", path, fmt.Sprintf(`{"revision":%s,"clear":true}`, second["revision"]), cookie, csrf), 200, "", replacement)
	check(request(p, "GET", path, "", cookie, ""), 200, "", replacement)
	if calls != 2 {
		t.Fatal("only explicit key saves should look up the provider catalog")
	}
}

func TestBinanceCatalogRejectsIncompleteData(t *testing.T) {
	for _, body := range []string{
		`{"symbols":[]}`, `{"symbols":[{"symbol":"AAPL"},{"symbol":"AAPL"}]}`,
		`{"symbols":[{"symbol":"AAPL"}],"total":2}`, `{"symbols":[{}]}`, `{"symbols":[{"symbol":"AAPL"}]} {}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, body) }))
		count, err := readBinanceCatalogCount(context.Background(), server.Client(), server.URL, strings.Repeat("A", 64))
		server.Close()
		if err == nil || count != 0 {
			t.Fatal("invalid directory was accepted")
		}
	}
}

func TestBinanceCatalogRejectsPartialReplacementWithoutSaving(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	const path = "/api/binance-stocks-catalog"
	original := strings.Repeat("A1", 32)
	replacement := strings.Repeat("B2", 32)
	var body string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, body)
	}))
	defer upstream.Close()
	p.binanceCatalogLookup = func(ctx context.Context, key string) (int, error) {
		return readBinanceCatalogCount(ctx, upstream.Client(), upstream.URL, key)
	}
	save := func(revision, key string) *httptest.ResponseRecorder {
		return request(p, "POST", path, fmt.Sprintf(`{"revision":%q,"api_key":%q}`, revision, key), cookie, csrf)
	}
	body = `{"symbols":[{"symbol":"BRK.B","tradability":"NONE"},{"symbol":"AAPL","listingTime":123}],"totalCount":2}`
	if got := save("unconfigured", original); got.Code != http.StatusOK || strings.Contains(got.Body.String(), original) {
		t.Fatalf("complete directory did not save safely: %d", got.Code)
	}
	before, err := loadBinanceCatalogState(p.binanceCatalogPath())
	if err != nil || before.APIKey != original || before.SymbolCount != 2 {
		t.Fatal("failed to load the exact saved credential and complete count")
	}
	for _, tc := range []struct{ name, json string }{
		{"has-more", `{"symbols":[{"symbol":"AAPL"}],"total":1,"hasMore":true}`},
		{"token", fmt.Sprintf(`{"symbols":[{"symbol":"AAPL"}],"nextPageToken":%q}`, replacement)},
		{"cursor", fmt.Sprintf(`{"symbols":[{"symbol":"AAPL"}],"nextCursor":%q}`, replacement)},
		{"error-envelope", fmt.Sprintf(`{"symbols":[{"symbol":"AAPL"}],"code":-2015,"msg":%q}`, replacement)},
		{"invalid-listing", `{"symbols":[{"symbol":"AAPL","listingTime":-1}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body = tc.json
			w := save(before.Revision, replacement)
			if w.Code != http.StatusFailedDependency || strings.Contains(w.Body.String(), original) || strings.Contains(w.Body.String(), replacement) {
				t.Errorf("invalid replacement was not safely rejected: %d", w.Code)
			}
			after, err := loadBinanceCatalogState(p.binanceCatalogPath())
			if err != nil || after != before {
				t.Fatal("rejected replacement changed the saved key, count, timestamp, or revision")
			}
		})
		if t.Failed() {
			break // The broken implementation has already overwritten the baseline.
		}
	}
}

func TestBinanceCatalogDoesNotFollowRedirects(t *testing.T) {
	escaped := make(chan struct{}, 1)
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { escaped <- struct{}{} }))
	defer other.Close()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer upstream.Close()
	if _, err := readBinanceCatalogCount(context.Background(), binanceCatalogClient, upstream.URL, strings.Repeat("A", 64)); err == nil {
		t.Fatal("redirect accepted")
	}
	select {
	case <-escaped:
		t.Fatal("credential request followed a redirect")
	default:
	}
}
