package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/webhook"
)

func TestPrepareNamedSenderRoutesOriginalEventTarget(t *testing.T) {
	var mu sync.Mutex
	got := map[string][]model.Event{}
	receiver := func(id string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var event model.Event
			if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
				t.Error(err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			if r.Header.Get("Authorization") != "secret-"+id {
				t.Errorf("endpoint %s received another endpoint's headers", id)
			}
			mu.Lock()
			got[id] = append(got[id], event)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		}))
	}
	a, b := receiver("A"), receiver("B")
	defer a.Close()
	defer b.Close()
	alerts := []config.SymbolAlert{
		{Market: "binance", Symbol: "BTCUSDT", Strategies: []config.AlertStrategy{{WebhookID: "A"}}},
		{Market: "binance", Symbol: "ETHUSDT", Strategies: []config.AlertStrategy{{WebhookID: "B"}}},
	}
	cfg := config.Config{Alerts: &alerts, Endpoints: []config.Endpoint{
		{ID: "A", URLEnv: "A_URL", HeadersEnv: "A_HEADERS"},
		{ID: "B", URLEnv: "B_URL", HeadersEnv: "B_HEADERS"},
	}, Webhook: config.WebhookConfig{Timeout: time.Second, AllowHTTP: true}}
	secrets := map[string]string{"A_URL": a.URL, "B_URL": b.URL, "A_HEADERS": `{"Authorization":"secret-A"}`, "B_HEADERS": `{"Authorization":"secret-B"}`}
	sender, err := PrepareNamedSender(cfg, func(name string) string { return secrets[name] })
	if err != nil || sender == nil {
		t.Fatalf("prepare sender=%v err=%v", sender, err)
	}
	// A queued event retains its original destination after current rules and
	// secret inputs change; the router must not re-resolve either at Send time.
	alerts[0].Strategies[0].WebhookID = "B"
	cfg.Endpoints[0].ID = "renamed"
	secrets["A_URL"] = b.URL
	secrets["A_HEADERS"] = `{"Authorization":"secret-B"}`
	for _, event := range []model.Event{
		{ID: "btc-event", RuleID: "same-rule", Symbol: "BTCUSDT", WebhookID: "A", ExpiresAt: time.Now().Add(time.Minute)},
		{ID: "eth-event", RuleID: "same-rule", Symbol: "ETHUSDT", WebhookID: "B", ExpiresAt: time.Now().Add(time.Minute)},
	} {
		if err := sender.Send(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got["A"]) != 1 || len(got["B"]) != 1 || got["A"][0].ID != "btc-event" || got["B"][0].ID != "eth-event" || got["A"][0].WebhookID != "A" || got["B"][0].WebhookID != "B" {
		t.Fatalf("cross-target delivery or broadcast: %#v", got)
	}
}

func TestPrepareNamedSenderRejectsMissingReferencedTarget(t *testing.T) {
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()
	for _, target := range []string{"", "missing"} {
		alerts := []config.SymbolAlert{{Strategies: []config.AlertStrategy{{WebhookID: target}}}}
		cfg := config.Config{Alerts: &alerts, Endpoints: []config.Endpoint{{ID: "default", URLEnv: "URL"}}, Webhook: config.WebhookConfig{Timeout: time.Second, AllowHTTP: true}}
		sender, err := PrepareNamedSender(cfg, func(name string) string {
			if name == "URL" {
				return receiver.URL
			}
			return ""
		})
		if err == nil || sender != nil {
			t.Fatalf("missing reference %q must refuse construction: sender=%v err=%v", target, sender, err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("configuration caused %d requests", calls.Load())
	}
}

func TestNamedRouterRejectsUnknownWithoutFallback(t *testing.T) {
	var calls atomic.Int32
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	}))
	defer receiver.Close()
	alerts := []config.SymbolAlert{{Strategies: []config.AlertStrategy{{WebhookID: "default"}}}}
	cfg := config.Config{Alerts: &alerts, Endpoints: []config.Endpoint{{ID: "default", URLEnv: "URL"}}, Webhook: config.WebhookConfig{Timeout: time.Second, AllowHTTP: true}}
	sender, err := PrepareNamedSender(cfg, func(name string) string {
		if name == "URL" {
			return receiver.URL
		}
		return ""
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"", "deleted", receiver.URL + "?secret=never-expose"} {
		err := sender.Send(context.Background(), model.Event{ID: "unknown", WebhookID: target, ExpiresAt: time.Now().Add(time.Minute)})
		if err == nil || webhook.Retryable(err) || strings.Contains(err.Error(), receiver.URL) || strings.Contains(err.Error(), "never-expose") {
			t.Fatalf("unknown target must fail safely without retry: %v", err)
		}
		if !strings.Contains(err.Error(), "target") {
			t.Fatalf("expected explicit target refusal: %v", err)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("unknown target fell back or broadcast: %d requests", calls.Load())
	}
}

func TestPrepareNamedSenderSkipsUnconfiguredUnusedEndpoint(t *testing.T) {
	alerts := []config.SymbolAlert{{Strategies: []config.AlertStrategy{{WebhookID: "A"}}}}
	cfg := config.Config{Alerts: &alerts, Endpoints: []config.Endpoint{
		{ID: "default", URLEnv: "UNSET_URL", HeadersEnv: "UNSET_HEADERS"},
		{ID: "A", URLEnv: "A_URL"},
	}, Webhook: config.WebhookConfig{Timeout: time.Second}}
	sender, err := PrepareNamedSender(cfg, func(name string) string {
		if name == "A_URL" {
			return "https://example.invalid/never-requested"
		}
		return ""
	})
	if err != nil || sender == nil {
		t.Fatalf("unused empty endpoint must not block alerts: %v", err)
	}
}

func TestPrepareNamedSenderRejectsDuplicateEndpointID(t *testing.T) {
	alerts := []config.SymbolAlert{{Strategies: []config.AlertStrategy{{WebhookID: "A"}}}}
	cfg := config.Config{Alerts: &alerts, Endpoints: []config.Endpoint{{ID: "A", URLEnv: "A_URL"}, {ID: "A", URLEnv: "B_URL"}}, Webhook: config.WebhookConfig{Timeout: time.Second}}
	sender, err := PrepareNamedSender(cfg, func(name string) string {
		if strings.HasSuffix(name, "_URL") {
			return "https://example.invalid/never-requested"
		}
		return ""
	})
	if err == nil || sender != nil {
		t.Fatalf("duplicate endpoint must not overwrite another target: sender=%v err=%v", sender, err)
	}
}

func TestPrepareNamedSenderValidatesEveryConfiguredEndpointSafely(t *testing.T) {
	for _, tc := range []struct {
		name      string
		url       string
		headers   string
		timeout   time.Duration
		allowHTTP bool
	}{
		{name: "used empty URL", timeout: time.Second},
		{name: "malformed secret URL", url: "https://user:secret-password@example.invalid/path?token=secret-token", timeout: time.Second},
		{name: "invalid JSON headers", url: "https://example.invalid/path?token=secret-token", headers: `{"Authorization":"secret-header"`, timeout: time.Second},
		{name: "non-string headers", url: "https://example.invalid", headers: `{"Authorization":123}`, timeout: time.Second},
		{name: "reserved routing header", url: "https://example.invalid", headers: `{"Host":"secret-header"}`, timeout: time.Second},
		{name: "zero timeout", url: "https://example.invalid"},
		{name: "HTTP forbidden", url: "http://127.0.0.1:1/path?token=secret-token", timeout: time.Second},
		{name: "nonloopback HTTP forbidden", url: "http://example.invalid/path?token=secret-token", timeout: time.Second, allowHTTP: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			alerts := []config.SymbolAlert{{Strategies: []config.AlertStrategy{{WebhookID: "A"}}}}
			cfg := config.Config{Alerts: &alerts, Endpoints: []config.Endpoint{{ID: "A", URLEnv: "SECRET_URL_ENV", HeadersEnv: "SECRET_HEADERS_ENV"}}, Webhook: config.WebhookConfig{Timeout: tc.timeout, AllowHTTP: tc.allowHTTP}}
			sender, err := PrepareNamedSender(cfg, func(name string) string {
				if name == "SECRET_URL_ENV" {
					return tc.url
				}
				return tc.headers
			})
			if err == nil || sender != nil {
				t.Fatalf("invalid endpoint accepted: sender=%v err=%v", sender, err)
			}
			for _, secret := range []string{"secret-password", "secret-token", "secret-header", "SECRET_URL_ENV", "SECRET_HEADERS_ENV", "example.invalid", "127.0.0.1"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error leaked secret %q: %v", secret, err)
				}
			}
		})
	}
}

func TestPrepareNamedSenderRejectsUnconfiguredSecondUsedTarget(t *testing.T) {
	alerts := []config.SymbolAlert{{Strategies: []config.AlertStrategy{{WebhookID: "A"}, {WebhookID: "B"}}}}
	cfg := config.Config{Alerts: &alerts, Endpoints: []config.Endpoint{{ID: "A", URLEnv: "A_URL"}, {ID: "B", URLEnv: "B_URL"}}, Webhook: config.WebhookConfig{Timeout: time.Second}}
	sender, err := PrepareNamedSender(cfg, func(name string) string {
		if name == "A_URL" {
			return "https://example.invalid/never-requested"
		}
		return ""
	})
	if err == nil || sender != nil {
		t.Fatalf("every used target must validate, not only first: sender=%v err=%v", sender, err)
	}
}

func TestPrepareNamedSenderNoAlertsNeedsNoSecrets(t *testing.T) {
	for _, alerts := range [][]config.SymbolAlert{nil, {}, {{Market: "binance", Symbol: "BTCUSDT"}}} {
		cfg := config.Config{Alerts: &alerts, Endpoints: []config.Endpoint{{ID: "default", URLEnv: "UNSET_URL", HeadersEnv: "UNSET_HEADERS"}}}
		sender, err := PrepareNamedSender(cfg, func(string) string {
			t.Fatal("observation-only configuration must not read webhook secrets")
			return ""
		})
		if err != nil || sender != nil {
			t.Fatalf("no alerts: sender=%v err=%v", sender, err)
		}
	}
}
