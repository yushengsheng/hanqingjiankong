package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/webpanel"
)

func TestSetupWebServerActivatesExistingLoginWithoutRestart(t *testing.T) {
	dir := t.TempDir()
	state := filepath.Join(dir, "state.json")
	seedOfferCache(t, state)
	auth := filepath.Join(dir, "auth.json")
	setup := filepath.Join(dir, "setup.json")
	cfg := filepath.Join(dir, "config.yaml")
	if err := webpanel.ProvisionSetup(auth, setup); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(setup)
	var token struct{ Token string }
	if err := json.Unmarshal(data, &token); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte("dry_run: true\ndatabase: state.db\nmarkets:\n  binance:\n    symbols: []\nalerts: []\n"), 0600); err != nil {
		t.Fatal(err)
	}
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := reserved.Addr().String()
	_ = reserved.Close()
	logs := make(webLogLines, 64)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan int, 1)
	go func() {
		done <- Run(ctx, []string{"--config", cfg, "--state-file", state, "--auth-file", auth, "--setup-file", setup, "--listen", listen, "--behind-proxy"}, io.Discard, logs)
	}()
	defer func() {
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("server exit=%d", code)
			}
		case <-time.After(3 * time.Second):
			t.Error("server did not stop")
		}
	}()
	ready := false
	for !ready {
		select {
		case line := <-logs:
			var entry struct{ Listen string }
			_ = json.Unmarshal([]byte(line), &entry)
			ready = entry.Listen != ""
		case code := <-done:
			done <- code
			t.Fatalf("server exited before setup: %d", code)
		case <-ctx.Done():
			t.Fatal("server not ready")
		}
	}
	client := &http.Client{Timeout: 5 * time.Second} // PBKDF2 under -race exceeds one second on a single CPU.
	call := func(method, path, body string, cookie *http.Cookie) (int, []byte, []*http.Cookie) {
		t.Helper()
		r, err := http.NewRequestWithContext(ctx, method, "http://"+listen+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Real-IP", "127.0.0.1")
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-Market-Setup-Token", token.Token)
		if cookie != nil {
			r.AddCookie(cookie)
		}
		response, err := client.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		return response.StatusCode, data, response.Cookies()
	}
	if status, data, _ := call("GET", "/api/setup", "", nil); status != 200 || !strings.Contains(string(data), `"enabled":true`) {
		t.Fatalf("setup status=%d body=%s", status, data)
	}
	if status, data, _ := call("GET", "/", "", nil); status != 200 || !strings.Contains(string(data), "setup.js") {
		t.Fatalf("root setup status=%d", status)
	}
	if status, _, _ := call("GET", "/api/status", "", nil); status != 503 {
		t.Fatalf("uninitialized status=%d", status)
	}
	body := `{"username":"new_owner","password":"a-private-password-123","password_confirm":"a-private-password-123"}`
	if status, _, cookies := call("POST", "/api/setup", body, nil); status != 201 || len(cookies) != 0 {
		t.Fatalf("setup POST=%d cookies=%d", status, len(cookies))
	}
	if status, _, _ := call("GET", "/api/settings", "", nil); status != 401 {
		t.Fatalf("no session should be issued: %d", status)
	}
	status, _, cookies := call("POST", "/api/login", `{"username":"new_owner","password":"a-private-password-123"}`, nil)
	if status != 200 || len(cookies) != 1 {
		t.Fatalf("new login=%d", status)
	}
	if status, data, _ := call("GET", "/api/black-friday", "", cookies[0]); status != 200 || !bytes.Contains(data, []byte("Local offer fixture")) {
		t.Fatal("could not load saved offers after first login")
	}
	for _, path := range []string{"/api/settings", "/api/status", "/api/diagnostics"} {
		if status, _, _ := call("GET", path, "", cookies[0]); status != 200 {
			t.Errorf("authenticated route %s=%d", path, status)
		}
	}
	if status, data, _ := call("GET", "/", "", nil); status != 200 || !strings.Contains(string(data), "app.js") {
		t.Fatalf("normal root=%d", status)
	}
}

func TestInitSetupRefusesExistingAuthAndInvalidModes(t *testing.T) {
	for _, kind := range []string{"existing-auth", "auth-symlink", "same-path", "listen", "check", "once", "dry-run", "version", "empty-path"} {
		t.Run(kind, func(t *testing.T) {
			dir := t.TempDir()
			auth := filepath.Join(dir, "auth.json")
			setup := filepath.Join(dir, "setup.json")
			args := []string{"--init-setup", "--auth-file", auth, "--setup-file", setup}
			switch kind {
			case "existing-auth":
				if err := os.WriteFile(auth, []byte("preserve-existing-auth"), 0600); err != nil {
					t.Fatal(err)
				}
			case "auth-symlink":
				if err := os.Symlink(filepath.Join(dir, "missing"), auth); err != nil {
					t.Fatal(err)
				}
			case "same-path":
				args = append(args, "--setup-file", auth)
			case "empty-path":
				args = append(args, "--setup-file", "")
			case "listen":
				args = append(args, "--listen", "127.0.0.1:12345")
			default:
				args = append(args, "--"+kind)
			}
			var out, errs bytes.Buffer
			if code := Run(t.Context(), args, &out, &errs); code != 2 {
				t.Fatalf("invalid init exit=%d", code)
			}
			if _, err := os.Lstat(setup); !os.IsNotExist(err) {
				t.Fatal("invalid init created token")
			}
			if kind == "existing-auth" {
				data, _ := os.ReadFile(auth)
				if string(data) != "preserve-existing-auth" {
					t.Fatal("existing auth modified")
				}
			}
		})
	}
}

func TestInitSetupCreatesPrivateTokenWithoutCredentialsOrTLS(t *testing.T) {
	dir := t.TempDir()
	auth := filepath.Join(dir, "auth-parent", "auth.json")
	setup := filepath.Join(dir, "setup-parent", "setup.json")
	var out, errs bytes.Buffer
	code := Run(context.Background(), []string{"--init-setup", "--auth-file", auth, "--setup-file", setup}, &out, &errs)
	if code != 0 {
		t.Fatalf("init-setup code=%d stderr=%q", code, errs.String())
	}
	data, err := os.ReadFile(setup)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Version int    `json:"version"`
		Token   string `json:"token"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	token, err := hex.DecodeString(doc.Token)
	if err != nil || len(token) != 32 || doc.Version != 1 {
		t.Fatal("invalid random token schema")
	}
	if strings.Contains(out.String()+errs.String(), doc.Token) || !strings.Contains(out.String(), setup) {
		t.Fatal("token leaked or location missing")
	}
	st, err := os.Stat(setup)
	if err != nil || st.Mode().Perm() != 0600 {
		t.Fatal("unsafe token file mode")
	}
	if st, err := os.Stat(filepath.Dir(auth)); err != nil || !st.IsDir() {
		t.Fatal("auth parent not created")
	}
	if _, err := os.Lstat(auth); !os.IsNotExist(err) {
		t.Fatal("must not create auth before web setup")
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 2 {
		t.Fatalf("unexpected outputs: %v", entries)
	}
	if code := Run(context.Background(), []string{"--init-setup", "--auth-file", auth, "--setup-file", setup}, &out, &errs); code != 2 {
		t.Fatalf("repeat code=%d", code)
	}
	after, _ := os.ReadFile(setup)
	if !bytes.Equal(data, after) {
		t.Fatal("setup token overwritten")
	}
}
