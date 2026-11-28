package webpanel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestExplicitLoopbackProxyAcceptsHTTPSAndKeepsClientRateLimits(t *testing.T) {
	p, _ := setupPanel(t)
	p.opt.TrustLoopbackProxy = true
	r := httptest.NewRequest("GET", "http://45.255.133.86:18723/", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Real-IP", "198.51.100.10")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatalf("trusted proxy blocked status%d %s", w.Code, w.Body.String())
	}
}
func TestLoopbackProxyPreservesCSRFAndPerClientLimits(t *testing.T) {
	p, _ := setupPanel(t)
	p.opt.TrustLoopbackProxy = true
	call := func(client, method, path, body string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://45.255.133.86:18723"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:4000"
		r.Header.Set("X-Forwarded-Proto", "https")
		r.Header.Set("X-Real-IP", client)
		r.Header.Set("Origin", "https://45.255.133.86:18723")
		r.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			r.AddCookie(cookie)
		}
		if csrf != "" {
			r.Header.Set("X-CSRF-Token", csrf)
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		return w
	}
	for i := 0; i < 8; i++ {
		if w := call("198.51.100.1", "POST", "/api/login", `{"username":"admin","password":"wrong"}`, nil, ""); w.Code != 401 {
			t.Fatal(w.Code)
		}
	}
	if w := call("198.51.100.1", "POST", "/api/login", `{"username":"admin","password":"a-strong-test-password"}`, nil, ""); w.Code != 429 {
		t.Fatal("client rate limit lost")
	}
	w := call("198.51.100.2", "POST", "/api/login", `{"username":"admin","password":"a-strong-test-password"}`, nil, "")
	if w.Code != 200 {
		t.Fatalf("other client blocked %d", w.Code)
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure {
		t.Fatal("cookie security lost behind proxy")
	}
	if w = call("198.51.100.2", "POST", "/api/logout", `{}`, cookies[0], ""); w.Code != 403 {
		t.Fatal("csrf lost behind proxy")
	}
}

func TestForwardedHeadersCannotBypassHTTPSWithoutExplicitTrustedProxy(t *testing.T) {
	for _, tc := range []struct {
		enabled               bool
		remote, proto, client string
	}{{false, "127.0.0.1:1234", "https", "198.51.100.1"}, {true, "198.51.100.1:1234", "https", "198.51.100.2"}, {true, "127.0.0.1:1234", "http", "198.51.100.1"}, {true, "127.0.0.1:1234", "https", ""}, {true, "127.0.0.1:1234", "https", "not-ip"}, {true, "127.0.0.1:1234", "https,http", "198.51.100.1"}} {
		p, _ := setupPanel(t)
		p.opt.TrustLoopbackProxy = tc.enabled
		r := httptest.NewRequest("GET", "http://45.255.133.86:18723/", nil)
		r.RemoteAddr = tc.remote
		r.Header.Set("X-Forwarded-Proto", tc.proto)
		r.Header.Set("X-Real-IP", tc.client)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != 400 {
			t.Fatalf("accepted spoofed proxy %+v status%d", tc, w.Code)
		}
	}
}
