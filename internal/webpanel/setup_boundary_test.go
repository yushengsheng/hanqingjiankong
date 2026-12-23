package webpanel

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSetupAcceptsUnrestrictedNonEmptyCredentials(t *testing.T) {
	cases := []struct {
		name, username, password string
		status                   int
	}{
		{"single-character-password", "a", "x", 201},
		{"unicode-and-symbols", "账户 @.🔒", "密", 201},
		{"over-former-password-limit", "owner", strings.Repeat("x", 257), 201},
		{"long-utf8-password", "owner", strings.Repeat("密", 2000), 201},
		{"long-username", strings.Repeat("用户!", 40), "x", 201},
		{"username-whitespace", " 账户 @ ", "x", 201},
		{"whitespace-credentials", " ", " ", 201},
		{"empty-username", "", "x", 400},
		{"empty-password", "owner", "", 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, authPath, _, token := setupFixture(t, func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil })
			body, _ := json.Marshal(map[string]string{"username": tc.username, "password": tc.password, "password_confirm": tc.password})
			if w := setupRequest(s, "POST", "/api/setup", token, string(body)); w.Code != tc.status {
				t.Fatalf("status=%d want=%d", w.Code, tc.status)
			}
			if tc.status == 201 {
				auth, exists, err := readPanelAuth(authPath)
				if err != nil || !exists || !auth.verify(tc.username, tc.password) {
					t.Fatal("password readback failed")
				}
			} else if _, err := os.Lstat(authPath); !os.IsNotExist(err) {
				t.Fatal("rejected credentials were persisted")
			}
		})
	}
}

func TestSetupUnrestrictedCredentialsCanLogIn(t *testing.T) {
	for _, tc := range []struct {
		name, username, password string
	}{
		{"padded-username-short-password", " 账户 @🔒 ", "x"},
		{"long-credentials", strings.Repeat("用户", 40), strings.Repeat("密", 2000)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			panel, _ := setupPanel(t)
			router, _, _, token := setupFixture(t, func(auth Auth) (http.Handler, error) {
				panel.opt.Auth = auth
				return panel, nil
			})
			body, _ := json.Marshal(map[string]string{"username": tc.username, "password": tc.password, "password_confirm": tc.password})
			if w := setupRequest(router, "POST", "/api/setup", token, string(body)); w.Code != 201 {
				t.Fatalf("setup status=%d", w.Code)
			}
			body, _ = json.Marshal(map[string]string{"username": tc.username, "password": tc.password})
			w := setupRequest(router, "POST", "/api/login", "", string(body))
			if w.Code != 200 || len(w.Result().Cookies()) != 1 {
				t.Fatalf("chosen credentials did not log in: status=%d", w.Code)
			}
			if response := request(panel, "GET", "/api/settings", "", w.Result().Cookies()[0], ""); response.Code != 200 {
				t.Fatalf("authenticated settings status=%d", response.Code)
			}
		})
	}
}

func TestSetupExistingAuthIgnoresEverySetupFile(t *testing.T) {
	for _, kind := range []string{"missing", "invalid", "unsafe", "symlink"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			authPath := filepath.Join(dir, "auth.json")
			setupPath := filepath.Join(dir, "setup.json")
			auth, err := MakeAuth("legacy", "a-legacy-password-123")
			if err != nil {
				t.Fatal(err)
			}
			original, _ := json.Marshal(auth)
			if err := os.WriteFile(authPath, original, 0600); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "invalid", "unsafe":
				if err := os.WriteFile(setupPath, []byte("broken setup"), 0600); err != nil {
					t.Fatal(err)
				}
				if kind == "unsafe" {
					if err := os.Chmod(setupPath, 0644); err != nil {
						t.Fatal(err)
					}
				}
			case "symlink":
				if err := os.Symlink(filepath.Join(dir, "missing"), setupPath); err != nil {
					t.Fatal(err)
				}
			}
			calls := 0
			s, err := NewSetupRouter(SetupOptions{AuthPath: authPath, SetupPath: setupPath, Factory: func(a Auth) (http.Handler, error) {
				calls++
				if !a.verify("legacy", "a-legacy-password-123") {
					t.Error("legacy login changed")
				}
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), nil
			}})
			if err != nil {
				t.Fatal(err)
			}
			if w := setupRequest(s, "GET", "/api/setup", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
				t.Fatal("existing auth setup enabled")
			}
			if w := setupRequest(s, "POST", "/api/setup", strings.Repeat("a", 64), `{}`); w.Code != 409 {
				t.Fatal("existing auth accepted setup")
			}
			if w := setupRequest(s, "GET", "/", "", ""); w.Code != 204 || calls != 1 {
				t.Fatal("legacy panel not reused")
			}
			current, _ := os.ReadFile(authPath)
			if !bytes.Equal(original, current) {
				t.Fatal("legacy auth changed")
			}
		})
	}
}

func TestSetupHTTPProxyAndSameOriginPolicy(t *testing.T) {
	cases := []struct {
		name                          string
		trusted                       bool
		remote, proto, client, origin string
		status                        int
	}{
		{"valid-loopback-proxy", true, "127.0.0.1:1", "https", "192.0.2.8", "https://panel.example", 200},
		{"ipv6-loopback-proxy", true, "[::1]:1", "https", "2001:db8::1", "https://panel.example", 200},
		{"not-opted-in", false, "127.0.0.1:1", "https", "192.0.2.8", "", 400},
		{"remote-forwarder", true, "192.0.2.9:1", "https", "192.0.2.8", "", 400},
		{"missing-https", true, "127.0.0.1:1", "http", "192.0.2.8", "", 400},
		{"missing-client", true, "127.0.0.1:1", "https", "", "", 400},
		{"appended-client", true, "127.0.0.1:1", "https", "192.0.2.8,192.0.2.9", "", 400},
		{"wrong-origin", true, "127.0.0.1:1", "https", "192.0.2.8", "https://evil.example", 403},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, _, _, _ := setupFixture(t, func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil })
			s.opt.TrustLoopbackProxy = tc.trusted
			r := httptest.NewRequest("GET", "http://panel.example/api/setup", nil)
			r.RemoteAddr = tc.remote
			r.Header.Set("X-Forwarded-Proto", tc.proto)
			r.Header.Set("X-Real-IP", tc.client)
			r.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			s.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("proxy status=%d want=%d", w.Code, tc.status)
			}
		})
	}
}

func TestSetupAssetsStillLoadAfterAnotherClientFinishes(t *testing.T) {
	s, _, _, token := setupFixture(t, func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil })
	if w := setupRequest(s, "GET", "/", "", ""); w.Code != 200 {
		t.Fatal("setup root unavailable")
	}
	body := `{"username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
	if w := setupRequest(s, "POST", "/api/setup", token, body); w.Code != 201 {
		t.Fatal("setup failed")
	}
	for _, path := range []string{"/setup.js", "/setup.css", logoPath} {
		if w := setupRequest(s, "GET", path, "", ""); w.Code != 200 {
			t.Errorf("in-flight setup page lost asset %s: %d", path, w.Code)
		}
	}
}

func TestSetupAssetsAreIsolatedPrivateAndNoInline(t *testing.T) {
	s, _, _, token := setupFixture(t, func(Auth) (http.Handler, error) { t.Fatal("setup page must not construct panel"); return nil, nil })
	for _, path := range []string{"/", "/setup.js", "/setup.css", logoPath} {
		w := setupRequest(s, "GET", path, "", "")
		if w.Code != 200 {
			t.Errorf("asset %s=%d", path, w.Code)
		}
		if w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Header().Get("Content-Security-Policy"), "script-src 'self'") || strings.Contains(w.Header().Get("Content-Security-Policy"), "unsafe-inline") {
			t.Fatal("unsafe setup response headers")
		}
		if strings.Contains(w.Body.String(), token) {
			t.Fatal("token rendered to public asset")
		}
		if path == logoPath && (w.Header().Get("Content-Type") != "image/png" || !bytes.Equal(w.Body.Bytes(), logoPNG)) {
			t.Fatal("setup logo does not match the embedded PNG")
		}
		if path == "/" && !strings.Contains(w.Header().Get("Content-Security-Policy"), "img-src 'self'") {
			t.Fatal("setup page must allow local images")
		}
		if path == "/" && (strings.Contains(w.Body.String(), "<script>") || strings.Contains(w.Body.String(), "<style>") || strings.Contains(w.Body.String(), "app.js")) {
			t.Fatal("setup loaded main app or inline code")
		}
	}
	for _, path := range []string{"/app.js", "/app.css", "/assets/index.html", "/api/session", "/api/login", "/api/status", "/api/settings"} {
		if w := setupRequest(s, "GET", path, "", ""); w.Code != 503 {
			t.Errorf("uninitialized route %s=%d", path, w.Code)
		}
	}
}

func TestSetupAuthPublicationFailureDoesNotConsumeToken(t *testing.T) {
	s, auth, setup, token := setupFixture(t, func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil })
	blocked := filepath.Join(filepath.Dir(auth), "blocked")
	if err := os.WriteFile(blocked, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	s.opt.AuthPath = filepath.Join(blocked, "auth.json")
	body := `{"username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
	if w := setupRequest(s, "POST", "/api/setup", token, body); w.Code < 400 {
		t.Fatal("failed publication reported success")
	}
	if _, err := readSetupToken(setup); err != nil {
		t.Fatal("failure consumed token")
	}
	s.opt.AuthPath = auth
	if w := setupRequest(s, "POST", "/api/setup", token, body); w.Code != 201 {
		t.Fatalf("safe retry after disk repair=%d", w.Code)
	}
}

func TestSetupTokenDeletionFailureCannotResetAccount(t *testing.T) {
	s, auth, setup, token := setupFixture(t, func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil })
	dir := filepath.Dir(setup)
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	// Keep the token directory unwritable while auth uses a distinct writable one.
	auth = filepath.Join(t.TempDir(), "auth.json")
	s.opt.AuthPath = auth
	body := `{"username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
	if w := setupRequest(s, "POST", "/api/setup", token, body); w.Code != 201 {
		t.Fatalf("publication should succeed despite token removal failure: %d", w.Code)
	}
	if _, err := os.Stat(setup); err != nil {
		t.Fatal("fixture did not hold undeletable token")
	}
	original, _ := os.ReadFile(auth)
	if w := setupRequest(s, "POST", "/api/setup", token, body); w.Code != 409 {
		t.Fatal("undeleted token allowed reuse")
	}
	after, _ := os.ReadFile(auth)
	if !bytes.Equal(original, after) {
		t.Fatal("reused token changed auth")
	}
}

func TestSetupFactoryBuiltOnceAcrossConcurrentNextRequests(t *testing.T) {
	calls := 0
	s, _, _, token := setupFixture(t, func(Auth) (http.Handler, error) {
		calls++
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), nil
	})
	body := `{"username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
	if w := setupRequest(s, "POST", "/api/setup", token, body); w.Code != 201 {
		t.Fatal("setup failed")
	}
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if w := setupRequest(s, "GET", "/", "", ""); w.Code != 204 {
				t.Errorf("next request=%d", w.Code)
			}
		}()
	}
	wg.Wait()
	if calls != 1 {
		t.Fatalf("factory calls=%d", calls)
	}
}

func TestSetupFactoryPartialFailureNeverCachesHandler(t *testing.T) {
	s, _, _, token := setupFixture(t, func(Auth) (http.Handler, error) {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), errors.New("factory partial failure")
	})
	body := `{"username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
	if w := setupRequest(s, "POST", "/api/setup", token, body); w.Code != 201 {
		t.Fatal("setup failed")
	}
	for range 2 {
		if w := setupRequest(s, "GET", "/", "", ""); w.Code != 503 {
			t.Fatalf("partially failed handler became live: %d", w.Code)
		}
	}
}

func TestSetupFactoryFailureDoesNotReopenSetup(t *testing.T) {
	s, auth, _, token := setupFixture(t, func(Auth) (http.Handler, error) { return nil, errors.New("synthetic private error") })
	body := `{"username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
	if w := setupRequest(s, "POST", "/api/setup", token, body); w.Code != 201 {
		t.Fatal("setup failed")
	}
	original, _ := os.ReadFile(auth)
	if w := setupRequest(s, "GET", "/", "", ""); w.Code != 503 || strings.Contains(w.Body.String(), "synthetic private error") {
		t.Fatal("factory error not safe")
	}
	if w := setupRequest(s, "POST", "/api/setup", token, body); w.Code != 409 {
		t.Fatal("factory failure reopened setup")
	}
	after, _ := os.ReadFile(auth)
	if !bytes.Equal(original, after) {
		t.Fatal("factory failure reset auth")
	}
}
