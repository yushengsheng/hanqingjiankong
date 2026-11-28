package webpanel

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestSetupTokenFileFailsClosed(t *testing.T) {
	for _, kind := range []string{"unsafe-mode", "symlink", "unknown", "duplicate", "null", "trailing", "oversize"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			auth := filepath.Join(dir, "auth.json")
			setup := filepath.Join(dir, "setup.json")
			if err := ProvisionSetup(auth, setup); err != nil {
				t.Fatal(err)
			}
			data, _ := os.ReadFile(setup)
			switch kind {
			case "unsafe-mode":
				if err := os.Chmod(setup, 0644); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := setup + ".target"
				if err := os.Rename(setup, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, setup); err != nil {
					t.Fatal(err)
				}
			case "unknown":
				data = append(data[:len(data)-1], []byte(`,"extra":1}`)...)
			case "duplicate":
				data = append(data[:len(data)-1], []byte(`,"version":1}`)...)
			case "null":
				data = []byte(`null`)
			case "trailing":
				data = append(data, []byte(`{}`)...)
			case "oversize":
				data = append(bytes.Repeat([]byte(" "), 5000), data...)
			}
			if kind != "unsafe-mode" && kind != "symlink" {
				if err := os.WriteFile(setup, data, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := NewSetupRouter(SetupOptions{AuthPath: auth, SetupPath: setup, Factory: func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil }}); err == nil {
				t.Fatal("invalid private setup file accepted")
			}
		})
	}
}

func TestSetupConcurrentRoutersPublishExactlyOneAuth(t *testing.T) {
	router, auth, setup, token := setupFixture(t, func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil })
	routers := []*SetupRouter{router}
	for range 7 {
		s, err := NewSetupRouter(router.opt)
		if err != nil {
			t.Fatal(err)
		}
		routers = append(routers, s)
	}
	var wg sync.WaitGroup
	codes := make(chan int, len(routers))
	start := make(chan struct{})
	for i, s := range routers {
		wg.Add(1)
		go func(i int, s *SetupRouter) {
			defer wg.Done()
			<-start
			body := `{"username":"owner` + string(rune('a'+i)) + `","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
			codes <- setupRequest(s, "POST", "/api/setup", token, body).Code
		}(i, s)
	}
	close(start)
	wg.Wait()
	close(codes)
	success := 0
	for code := range codes {
		if code == 201 {
			success++
		} else if code != 409 {
			t.Errorf("losing setup status=%d", code)
		}
	}
	if success != 1 {
		t.Fatalf("successes=%d", success)
	}
	a, exists, err := readPanelAuth(auth)
	if err != nil || !exists || !a.verify(a.Username, "a-private-password-123") {
		t.Fatal("incomplete winning auth")
	}
	if _, err := os.Lstat(setup); !os.IsNotExist(err) {
		t.Fatal("token still present")
	}
}

func TestSetupHTTPRequestsAcrossProcesses(t *testing.T) {
	if authPath := os.Getenv("MARKET_SETUP_HTTP_CHILD_AUTH"); authPath != "" {
		router, err := NewSetupRouter(SetupOptions{AuthPath: authPath, SetupPath: os.Getenv("MARKET_SETUP_HTTP_CHILD_FILE"), Factory: func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil }})
		if err != nil {
			os.Exit(4)
		}
		body := `{"username":"` + os.Getenv("MARKET_SETUP_HTTP_CHILD_USER") + `","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
		response := setupRequest(router, "POST", "/api/setup", os.Getenv("MARKET_SETUP_HTTP_CHILD_TOKEN"), body)
		if response.Code == 201 {
			os.Exit(0)
		}
		if response.Code == 409 || response.Code == 403 {
			os.Exit(3)
		}
		os.Exit(5)
	}
	_, auth, setup, token := setupFixture(t, func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil })
	cmds := make([]*exec.Cmd, 4)
	for i := range cmds {
		cmds[i] = exec.Command(os.Args[0], "-test.run=^TestSetupHTTPRequestsAcrossProcesses$")
		cmds[i].Env = append(os.Environ(), "MARKET_SETUP_HTTP_CHILD_AUTH="+auth, "MARKET_SETUP_HTTP_CHILD_FILE="+setup, "MARKET_SETUP_HTTP_CHILD_TOKEN="+token, "MARKET_SETUP_HTTP_CHILD_USER=owner"+string(rune('a'+i)))
		if err := cmds[i].Start(); err != nil {
			t.Fatal(err)
		}
	}
	success := 0
	for _, cmd := range cmds {
		err := cmd.Wait()
		if err == nil {
			success++
		} else if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 3 {
			t.Fatal(err)
		}
	}
	if success != 1 {
		t.Fatalf("process HTTP successes=%d", success)
	}
	a, exists, err := readPanelAuth(auth)
	if err != nil || !exists || !a.verify(a.Username, "a-private-password-123") {
		t.Fatal("winning process auth readback failed")
	}
}

func TestSetupExclusivePublicationAcrossProcesses(t *testing.T) {
	if path := os.Getenv("MARKET_SETUP_CHILD_PATH"); path != "" {
		if err := publishPrivateExclusive(path, []byte(os.Getenv("MARKET_SETUP_CHILD_VALUE"))); err != nil {
			os.Exit(3)
		}
		os.Exit(0)
	}
	path := filepath.Join(t.TempDir(), "auth.json")
	cmds := make([]*exec.Cmd, 6)
	for i := range cmds {
		cmds[i] = exec.Command(os.Args[0], "-test.run=^TestSetupExclusivePublicationAcrossProcesses$")
		cmds[i].Env = append(os.Environ(), "MARKET_SETUP_CHILD_PATH="+path, "MARKET_SETUP_CHILD_VALUE="+strings.Repeat(string(rune('a'+i)), 4096))
		if err := cmds[i].Start(); err != nil {
			t.Fatal(err)
		}
	}
	success := 0
	for _, cmd := range cmds {
		err := cmd.Wait()
		if err == nil {
			success++
		} else if e, ok := err.(*exec.ExitError); !ok || e.ExitCode() != 3 {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) != 4096 || !bytes.Equal(data, bytes.Repeat(data[:1], 4096)) || success != 1 {
		t.Fatalf("publication successes=%d length=%d err=%v", success, len(data), err)
	}
}

func setupRequest(h http.Handler, method, path, token, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "https://panel.example"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "https://panel.example")
	r.Header.Set("X-Market-Setup-Token", token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func setupFixture(t *testing.T, factory func(Auth) (http.Handler, error)) (*SetupRouter, string, string, string) {
	t.Helper()
	dir := t.TempDir()
	auth := filepath.Join(dir, "auth.json")
	setup := filepath.Join(dir, "setup.json")
	if err := ProvisionSetup(auth, setup); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(setup)
	var doc SetupToken
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	router, err := NewSetupRouter(SetupOptions{AuthPath: auth, SetupPath: setup, Factory: factory})
	if err != nil {
		t.Fatal(err)
	}
	return router, auth, setup, doc.Token
}

func TestSetupSecurityRejectsUnsafeTransportAndStrictJSON(t *testing.T) {
	good := `{"username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
	for name, edit := range map[string]func(*http.Request){
		"http": func(r *http.Request) { r.TLS = nil },
		"forged-proxy": func(r *http.Request) {
			r.TLS = nil
			r.Header.Set("X-Forwarded-Proto", "https")
			r.Header.Set("X-Real-IP", "192.0.2.9")
			r.RemoteAddr = "127.0.0.1:4321"
		},
		"cross-origin":  func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") },
		"fetch-site":    func(r *http.Request) { r.Header.Set("Sec-Fetch-Site", "cross-site") },
		"missing-token": func(r *http.Request) { r.Header.Del("X-Market-Setup-Token") },
		"wrong-token":   func(r *http.Request) { r.Header.Set("X-Market-Setup-Token", strings.Repeat("0", 64)) },
	} {
		t.Run(name, func(t *testing.T) {
			router, _, _, token := setupFixture(t, func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil })
			r := httptest.NewRequest("POST", "https://panel.example/api/setup", strings.NewReader(good))
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("X-Market-Setup-Token", token)
			edit(r)
			w := httptest.NewRecorder()
			router.ServeHTTP(w, r)
			if w.Code < 400 {
				t.Fatalf("unsafe setup accepted: %d", w.Code)
			}
		})
	}
	for _, body := range []string{
		`null`, `[]`, `{}`, `{"username":null,"password":"a-private-password-123","password_confirm":"a-private-password-123"}`,
		`{"username":"bad","username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`,
		`{"Username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`,
		`{"username":"owner","password":null,"password_confirm":null}`,
		`{"username":"owner","password":"a-private-password-123","password_confirm":"different-password"}`,
		`{"username":"owner","password":"short","password_confirm":"short"}`,
		`{"username":"space name","password":"a-private-password-123","password_confirm":"a-private-password-123"}`,
		strings.TrimSuffix(good, "}") + `,"other":1}`, good + `{}`, strings.Repeat(" ", 5000) + good,
	} {
		router, auth, _, token := setupFixture(t, func(Auth) (http.Handler, error) { return http.NotFoundHandler(), nil })
		if w := setupRequest(router, "POST", "/api/setup", token, body); w.Code != 400 {
			t.Errorf("bad JSON accepted: status=%d body=%.90s", w.Code, body)
		}
		if _, err := os.Lstat(auth); !os.IsNotExist(err) {
			t.Error("rejected JSON persisted credentials")
		}
	}
}

func TestSetupFirstUsePersistsAndLazilyActivatesLogin(t *testing.T) {
	calls := 0
	router, authPath, setupPath, token := setupFixture(t, func(auth Auth) (http.Handler, error) {
		calls++
		if !auth.verify("owner", "a-private-password-123") {
			t.Error("new auth cannot verify chosen password")
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(204) }), nil
	})
	status := setupRequest(router, "GET", "/api/setup", "", "")
	if status.Code != 200 || !strings.Contains(status.Body.String(), `"enabled":true`) {
		t.Fatalf("setup unavailable: %d %s", status.Code, status.Body.String())
	}
	for _, path := range []string{"/api/status", "/api/settings", "/api/diagnostics", "/api/webhook/test"} {
		if w := setupRequest(router, "GET", path, "", ""); w.Code != 503 {
			t.Fatalf("uninitialized route %s: %d", path, w.Code)
		}
	}
	if calls != 0 {
		t.Fatal("factory called before authentication is provisioned")
	}
	body := `{"username":"owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
	w := setupRequest(router, "POST", "/api/setup", token, body)
	if w.Code != 201 || !strings.Contains(w.Body.String(), `"setup_complete":true`) {
		t.Fatalf("setup failed: %d %s", w.Code, w.Body.String())
	}
	if len(w.Result().Cookies()) != 0 {
		t.Fatal("setup must not auto-login")
	}
	data, err := os.ReadFile(authPath)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("a-private-password-123")) || bytes.Contains(data, []byte(token)) {
		t.Fatal("plaintext persisted in auth")
	}
	st, _ := os.Stat(authPath)
	if st.Mode().Perm() != 0600 {
		t.Fatal("auth mode not 0600")
	}
	if _, err := os.Lstat(setupPath); !os.IsNotExist(err) {
		t.Fatal("setup token not retired")
	}
	if calls != 0 {
		t.Fatal("factory should be activated on next request")
	}
	if w := setupRequest(router, "GET", "/", "", ""); w.Code != 204 || calls != 1 {
		t.Fatalf("lazy bootstrap failed: %d calls=%d", w.Code, calls)
	}
	if w := setupRequest(router, "GET", "/api/setup", "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"enabled":false`) {
		t.Fatal("setup not disabled")
	}
	if w := setupRequest(router, "POST", "/api/setup", token, body); w.Code != 409 {
		t.Fatal("setup token reused")
	}
	after, _ := os.ReadFile(authPath)
	if !bytes.Equal(data, after) {
		t.Fatal("credentials overwritten")
	}
}
