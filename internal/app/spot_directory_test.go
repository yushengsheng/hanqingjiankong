package app

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/extreme"
)

type appSpotTransport func(*http.Request) (*http.Response, error)

func (f appSpotTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

type webLogLines chan string

func (c webLogLines) Write(p []byte) (int, error) {
	select {
	case c <- string(p):
	default:
	}
	return len(p), nil
}

func TestWebSpotDirectoryFromInjectedPublicMetadata(t *testing.T) {
	f := lifecycleFixture(t)
	f.cfg.Extreme = new(config.DefaultExtremeConfig())
	data, err := os.ReadFile(filepath.Join(filepath.Dir(f.authPath), "login.json"))
	if err != nil {
		t.Fatal(err)
	}
	var login struct {
		Username string
		Password string
	}
	if err := json.Unmarshal(data, &login); err != nil || login.Username == "" || login.Password == "" {
		t.Fatal("could not read temporary login fixture")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = fmt.Fprint(w, `{"symbols":[{"symbol":"ETHBTC","baseAsset":"ETH","quoteAsset":"BTC","status":"TRADING","isSpotTradingAllowed":true}]}`)
	}))
	t.Cleanup(server.Close)
	local, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	directory := extreme.NewSpotDirectory(&http.Client{Transport: appSpotTransport(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = local.Scheme, local.Host
		return server.Client().Transport.RoundTrip(r)
	})})
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	reserved, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	listen := reserved.Addr().String()
	_ = reserved.Close()
	logs := make(webLogLines, 64)
	done := make(chan int, 1)
	go func() {
		done <- serveWebWithSpotDirectory(ctx, f.cfg, nil, f.configPath, f.statePath, f.authPath, "", "", listen, io.Discard, logs, directory, true)
	}()
	defer func() {
		cancel()
		select {
		case code := <-done:
			if code != 0 {
				t.Errorf("web exited with code %d", code)
			}
		case <-time.After(3 * time.Second):
			t.Error("web app did not stop")
		}
	}()
	var address string
	for address == "" {
		select {
		case line := <-logs:
			var entry struct{ Listen string }
			if json.Unmarshal([]byte(line), &entry) == nil {
				address = entry.Listen
			}
		case <-ctx.Done():
			t.Fatal("web app did not become ready")
		}
	}
	client := &http.Client{Timeout: time.Second}
	call := func(method, path, body string, cookie *http.Cookie) (int, []byte, []*http.Cookie) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, method, "http://"+address+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Forwarded-Proto", "https")
		req.Header.Set("X-Real-IP", "127.0.0.1")
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode, b, resp.Cookies()
	}
	const path = "/api/spot-extreme-symbols?q=eth&offset=0&limit=50"
	if status, _, _ := call("GET", path, "", nil); status != 401 {
		t.Fatalf("anonymous catalog returned %d", status)
	}
	loginBody, err := json.Marshal(map[string]string{"username": login.Username, "password": login.Password})
	if err != nil {
		t.Fatal(err)
	}
	status, _, cookies := call("POST", "/api/login", string(loginBody), nil)
	if status != 200 || len(cookies) != 1 {
		t.Fatalf("fixture login failed: %d", status)
	}
	for {
		status, body, _ := call("GET", path, "", cookies[0])
		if status != 200 {
			t.Fatalf("authenticated spot catalog returned %d: %s", status, body)
		}
		var view extreme.SpotDirectoryView
		if err := json.Unmarshal(body, &view); err != nil {
			t.Fatal(err)
		}
		if view.Total == 1 && len(view.Items) == 1 && view.Items[0].Symbol == "ETHBTC" && view.Items[0].QuoteAsset == "BTC" && view.Items[0].State == "unavailable" {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatalf("catalog did not expose the loaded metadata: %+v", view)
		case <-time.After(5 * time.Millisecond):
		}
	}
}
