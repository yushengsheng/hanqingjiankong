package webpanel

import (
	"context"
	"encoding/json"
	"errors"
	"marketwatch/internal/config"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestEquationEventsContractAndIsolation(t *testing.T) {
	p, dir := setupPanel(t)
	calls, writes, statuses := 0, 0, 0
	p.opt.Apply = func(_ config.Config, _ map[string]string, _ func() error) error {
		writes++
		return errors.New("unexpected write")
	}
	p.opt.Status = func() any { statuses++; return nil }
	var args []any
	type contextKey struct{}
	p.opt.EquationEvents = func(ctx context.Context, channel, before string, limit int) (any, error) {
		calls++
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) > 2*time.Second || ctx.Value(contextKey{}) != "preserved" {
			t.Error("missing bounded request context")
		}
		args = []any{channel, before, limit}
		return map[string]any{"source": "equationnews", "items": []any{}, "next_cursor": "opaque", "has_more": true}, nil
	}
	cookie, csrf := login(t, p)
	beforeFiles, _ := os.ReadDir(dir)
	requestBefore := func(query string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://127.0.0.1:18443/api/equation-events"+query, nil)
		r = r.WithContext(context.WithValue(r.Context(), contextKey{}, "preserved"))
		r.AddCookie(cookie)
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		return w
	}
	for _, tc := range []struct {
		query, channel, before string
		limit                  int
	}{
		{"", "all", "", 20}, {"?channel=pricechange&limit=1", "pricechange", "", 1},
		{"?channel=major&before=opaque%2B%2F%3D&limit=50", "major", "opaque+/=", 50},
		{"?channel=tfmoves&limit=20", "tfmoves", "", 20},
	} {
		w := requestBefore(tc.query)
		if w.Code != 200 || !reflect.DeepEqual(args, []any{tc.channel, tc.before, tc.limit}) || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("query=%s code=%d args=%v body=%s", tc.query, w.Code, args, w.Body)
		}
		var doc map[string]any
		if json.Unmarshal(w.Body.Bytes(), &doc) != nil || doc["source"] != "equationnews" {
			t.Fatalf("bad snapshot: %s", w.Body)
		}
	}
	count := calls
	for _, query := range []string{
		"?channel=all&channel=major", "?limit=20&limit=20", "?before=x&before=y", "?url=https://evil.test", "?path=/private/file", "?channel=ALL", "?channel=", "?limit=", "?before=", "?limit=0", "?limit=51", "?limit=-1", "?limit=%2B2", "?limit=1.5", "?limit=999999999999999999999999", "?before=%0A", "?before=%20abc", "?before=%E4%B8%AD", "?before=" + strings.Repeat("x", 513), "?before=%zz", "?channel=all;limit=2", "?" + strings.Repeat("x", 2049),
	} {
		w := requestBefore(query)
		if w.Code != 400 || calls != count {
			t.Errorf("invalid query accepted: %s status=%d calls=%d", query, w.Code, calls)
		}
	}
	for _, method := range []string{"POST", "PUT", "DELETE", "HEAD"} {
		w := request(p, method, "/api/equation-events", "{}", cookie, csrf)
		if w.Code != 405 || calls != count {
			t.Errorf("method=%s status=%d calls=%d", method, w.Code, calls)
		}
	}
	if w := request(p, "GET", "/api/equation-events", "", nil, ""); w.Code != 401 || calls != count {
		t.Fatal("authentication bypass")
	}
	for _, headers := range []map[string]string{{"Origin": "https://evil.invalid"}, {"Sec-Fetch-Site": "cross-site"}} {
		r := httptest.NewRequest("GET", "https://127.0.0.1:18443/api/equation-events", nil)
		r.AddCookie(cookie)
		for key, value := range headers {
			r.Header.Set(key, value)
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		if w.Code != 403 || calls != count {
			t.Fatal("same-origin bypass")
		}
	}
	p.opt.EquationEvents = func(context.Context, string, string, int) (any, error) {
		return nil, errors.New("/private/equation.db https://api.eqn.news/secret?token=secret")
	}
	w := request(p, "GET", "/api/equation-events", "", cookie, "")
	if w.Code != 503 || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "api.eqn.news") || strings.Contains(w.Body.String(), "token") {
		t.Fatalf("unsafe error: %d %s", w.Code, w.Body)
	}
	afterFiles, _ := os.ReadDir(dir)
	if writes != 0 || statuses != 0 || !reflect.DeepEqual(beforeFiles, afterFiles) {
		t.Fatalf("read affected other paths: writes=%d statuses=%d", writes, statuses)
	}
}

func TestEquationEventsUnavailableReadOnly(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, _ := login(t, p)
	w := request(p, "GET", "/api/equation-events", "", cookie, "")
	if w.Code != 503 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("read-only equation source unavailable: status=%d body=%s", w.Code, w.Body)
	}
}
