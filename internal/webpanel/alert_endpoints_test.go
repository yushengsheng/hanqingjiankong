package webpanel

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"

	"marketwatch/internal/config"
)

func directAlertAPI(p *Panel, handler func(http.ResponseWriter, *http.Request), body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "https://127.0.0.1/api/test", strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	p.mu.Lock()
	defer p.mu.Unlock()
	handler(w, r)
	return w
}

func setupSymbolPanel(t *testing.T) *Panel {
	t.Helper()
	p, _ := setupPanel(t)
	cfg, err := config.Parse([]byte(`markets:
  binance:
    symbols: [BTCUSDT, ETHUSDT]
    strategies: []
  alpaca:
    symbols: [AAPL]
    strategies: []
alerts: []
endpoints: []
`))
	if err != nil {
		t.Fatal(err)
	}
	p.cfg = cfg
	raw, err := config.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	p.revision = revisionOf(raw, p.secrets)
	return p
}

func TestSymbolAlertUpdatesOnlyOneInstrument(t *testing.T) {
	p := setupSymbolPanel(t)
	hooks := []any{map[string]any{"id": "desk", "name": "Desk", "url": "https://example.invalid/private"}}
	w := directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": p.revision, "webhooks": hooks})))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	for _, symbol := range []string{"BTCUSDT", "ETHUSDT"} {
		w = directAlertAPI(p, p.saveSymbolAlerts, string(mustJSON(map[string]any{"revision": p.revision, "market": "binance", "symbol": symbol, "strategies": []any{map[string]any{"id": "rise", "window": "1h", "direction": "up", "threshold_percent": 5, "cooldown": "1h", "reset_ratio": 0.8, "anchor_tolerance": "2m", "max_price_age": "2m", "webhook_id": "desk"}}})))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", symbol, w.Code, w.Body.String())
		}
	}
	w = directAlertAPI(p, p.saveSymbolAlerts, string(mustJSON(map[string]any{"revision": p.revision, "market": "binance", "symbol": "BTCUSDT", "strategies": []any{}})))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	forms := p.symbolAlertsForm()
	if len(forms) != 1 || forms[0].Symbol != "ETHUSDT" || len(forms[0].Strategies) != 1 || forms[0].Strategies[0].WebhookID != "desk" {
		t.Fatalf("other instrument changed: %#v", forms)
	}
	if len(p.cfg.Markets.Binance.Symbols) != 2 || len(p.cfg.Markets.Alpaca.Symbols) != 1 {
		t.Fatal("watchlist changed")
	}
}

func TestNewWebhookRequiresExplicitURLNotAmbientEnvironment(t *testing.T) {
	p := setupSymbolPanel(t)
	t.Setenv("MARKET_WEBHOOK_desk_URL", "https://ambient.invalid/PRIVATE")
	w := directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": p.revision, "webhooks": []any{map[string]any{"id": "desk", "name": "Desk"}}})))
	if w.Code != 400 {
		t.Fatalf("new endpoint reused ambient secret: %d %s", w.Code, w.Body.String())
	}
	if len(p.cfg.Endpoints) != 0 || len(p.secrets) != 0 {
		t.Fatal("failed save mutated state")
	}
}

func TestNamedWebhookStrictInputsAndFailedSavesAreAtomic(t *testing.T) {
	p := setupSymbolPanel(t)
	rev := p.revision
	cases := []string{
		`{"webhooks":[{"id":"desk","name":"Desk","url":null}]}`,
		`{"webhooks":[{"id":"desk","name":"Desk","url":"https://example.invalid","headers":null}]}`,
		`{"webhooks":[{"id":"desk","name":"Desk","url":"https://example.invalid","headers":{"Authorization":null}}]}`,
		`{"webhooks":[{"id":"desk","name":"Desk","url":"https://example.invalid","url_env":"ALPACA_API_KEY"}]}`,
		`{"webhooks":[{"id":"desk","name":"Desk","url":"http://example.invalid"}]}`,
		`{"webhooks":[{"id":"desk","name":"Desk","url":"https://example.invalid","headers":{"Host":"evil.invalid"}}]}`,
		`{"webhooks":[{"id":"desk","name":"Desk","url":"https://example.invalid","headers":{"Authorization":"Bearer x\r\nInjected: true"}}]}`,
		`{"webhooks":[{"id":"desk","name":"Desk","url":"https://example.invalid"},{"id":"desk","name":"Again","url":"https://example.invalid"}]}`,
		`{"webhooks":[{"id":"desk-a","name":"A","url":"https://example.invalid"},{"id":"deska","name":"B","url":"https://example.invalid"}]}`,
		`{"webhooks":null}`, `{"webhooks":[] ,"unknown":true}`, `{}`,
	}
	for _, body := range cases {
		t.Run(body, func(t *testing.T) {
			body = `{"revision":"` + rev + `",` + strings.TrimPrefix(body, "{")
			w := directAlertAPI(p, p.saveWebhooks, body)
			if w.Code != 400 {
				t.Fatalf("got %d: %s", w.Code, w.Body.String())
			}
			if p.revision != rev || len(p.cfg.Endpoints) != 0 || len(p.secrets) != 0 {
				t.Fatal("invalid save mutated state")
			}
		})
	}
}

func savedDeskFixture(t *testing.T) *Panel {
	t.Helper()
	p := setupSymbolPanel(t)
	p.secrets[p.cfg.Alpaca.KeyEnv] = " KEY exact "
	p.secrets[p.cfg.Alpaca.SecretEnv] = " SeCrEt exact "
	w := directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": p.revision, "webhooks": []any{map[string]any{"id": "desk", "name": "Desk", "url": "https://example.invalid/CaseSensitive?key=AbC", "headers": map[string]string{"Authorization": "Bearer Exact Case"}}}})))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	return p
}
func alertFixtureBody(p *Panel, market, symbol, target string) string {
	return string(mustJSON(map[string]any{"revision": p.revision, "market": market, "symbol": symbol, "strategies": []any{map[string]any{"id": "rise", "window": "1h", "direction": "up", "threshold_percent": 5, "cooldown": "1h", "reset_ratio": 0.8, "anchor_tolerance": "2m", "max_price_age": "2m", "webhook_id": target}}}))
}
func TestNamedWebhookRenamePreservesSecretsAndReferencedDeletionFails(t *testing.T) {
	p := savedDeskFixture(t)
	beforeSecrets := cloneSecrets(p.secrets)
	markets := *p.cfg.Markets
	w := directAlertAPI(p, p.saveSymbolAlerts, alertFixtureBody(p, "binance", "BTCUSDT", "desk"))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	alerts := p.symbolAlertsForm()
	stale := p.revision
	w = directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": p.revision, "webhooks": []any{map[string]any{"id": "desk", "name": "值班 renamed", "url": ""}}})))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if !reflect.DeepEqual(beforeSecrets, p.secrets) || !reflect.DeepEqual(markets, *p.cfg.Markets) || !reflect.DeepEqual(alerts, p.symbolAlertsForm()) {
		t.Fatal("rename affected unrelated data or credentials")
	}
	w = directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": stale, "webhooks": []any{}})))
	if w.Code != 409 {
		t.Fatal("stale revision accepted")
	}
	rev := p.revision
	w = directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": rev, "webhooks": []any{}})))
	if w.Code != 400 || !strings.Contains(w.Body.String(), "先解除选择") || p.revision != rev {
		t.Fatalf("referenced delete %d %s", w.Code, w.Body.String())
	}
	w = directAlertAPI(p, p.saveSymbolAlerts, string(mustJSON(map[string]any{"revision": rev, "market": "binance", "symbol": "BTCUSDT", "strategies": []any{}})))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	e := p.cfg.Endpoints[0]
	w = directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": p.revision, "webhooks": []any{}})))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	if _, ok := p.secrets[e.URLEnv]; ok {
		t.Fatal("deleted target URL secret retained")
	}
	if _, ok := p.secrets[e.HeadersEnv]; ok {
		t.Fatal("deleted target headers retained")
	}
	if p.secrets[p.cfg.Alpaca.KeyEnv] != " KEY exact " {
		t.Fatal("Alpaca credential changed")
	}
}
func TestAlertAPIFailedApplyPreservesDiskRevisionAndMemory(t *testing.T) {
	p := savedDeskFixture(t)
	before, _ := os.ReadFile(p.opt.StatePath)
	rev := p.revision
	cfg, _ := config.Marshal(p.cfg)
	secrets := cloneSecrets(p.secrets)
	p.opt.Apply = func(_ config.Config, _ map[string]string, _ func() error) error { return errors.New("PRIVATE failure") }
	for _, tc := range []struct {
		handler func(http.ResponseWriter, *http.Request)
		body    string
	}{
		{p.saveSymbolAlerts, alertFixtureBody(p, "binance", "BTCUSDT", "desk")},
		{p.saveWebhooks, string(mustJSON(map[string]any{"revision": rev, "webhooks": []any{map[string]any{"id": "desk", "name": "Changed", "url": "https://other.invalid/private"}}}))},
	} {
		w := directAlertAPI(p, tc.handler, tc.body)
		if w.Code != 400 || strings.Contains(w.Body.String(), "PRIVATE") {
			t.Fatalf("failed apply %d %s", w.Code, w.Body.String())
		}
		after, _ := os.ReadFile(p.opt.StatePath)
		current, _ := config.Marshal(p.cfg)
		if !bytes.Equal(before, after) || !bytes.Equal(cfg, current) || p.revision != rev || !reflect.DeepEqual(secrets, p.secrets) {
			t.Fatal("failed apply mutated committed state")
		}
	}
}
func TestSymbolAlertRejectsInvalidInputsAndMissingTargets(t *testing.T) {
	p := savedDeskFixture(t)
	rev := p.revision
	valid := alertFixtureBody(p, "binance", "BTCUSDT", "desk")
	for _, body := range []string{
		strings.Replace(valid, `"webhook_id":"desk"`, `"webhook_id":"unknown"`, 1),
		strings.Replace(valid, `"threshold_percent":5`, `"threshold_percent":0`, 1),
		strings.Replace(valid, `"window":"1h"`, `"window":null`, 1),
		strings.Replace(valid, `"symbol":"BTCUSDT"`, `"symbol":"DOGEUSDT"`, 1),
		strings.Replace(valid, `"symbol":"BTCUSDT"`, `"symbol":""`, 1),
		strings.Replace(valid, `"symbol":"BTCUSDT"`, `"symbol":"   "`, 1),
		strings.Replace(valid, `"window":"1h"`, `"window":"1h","url":"https://override.invalid"`, 1),
		`{"revision":"` + rev + `","market":"binance","symbol":"BTCUSDT","strategies":null}`,
		`{"revision":"` + rev + `","market":"binance","symbol":"BTCUSDT"}`,
	} {
		w := directAlertAPI(p, p.saveSymbolAlerts, body)
		if w.Code != 400 || p.revision != rev || len(*p.cfg.Alerts) != 0 {
			t.Fatalf("invalid symbol save %d %s", w.Code, w.Body.String())
		}
	}
	e := p.cfg.Endpoints[0]
	p.secrets[e.URLEnv] = ""
	if w := directAlertAPI(p, p.saveSymbolAlerts, valid); w.Code != 400 {
		t.Fatal("unconfigured target accepted")
	}
}
func TestSymbolAlertMissingAlpacaCredentialsCanSaveDisabled(t *testing.T) {
	p := savedDeskFixture(t)
	p.secrets[p.cfg.Alpaca.KeyEnv] = ""
	p.secrets[p.cfg.Alpaca.SecretEnv] = ""
	w := directAlertAPI(p, p.saveSymbolAlerts, alertFixtureBody(p, "alpaca", "AAPL", "desk"))
	if w.Code != 200 || !strings.Contains(w.Body.String(), "credentials_required") {
		t.Fatalf("missing credentials %d %s", w.Code, w.Body.String())
	}
}

func TestNamedWebhookReplacementWithReusedDerivedKeysKeepsNewSecrets(t *testing.T) {
	p := setupSymbolPanel(t)
	for _, id := range []string{"desk-a", "deska"} {
		w := directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": p.revision, "webhooks": []any{map[string]any{"id": id, "name": "Desk", "url": "https://example.invalid/" + id}}})))
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", id, w.Code, w.Body.String())
		}
		e := p.cfg.Endpoints[0]
		if p.secrets[e.URLEnv] != "https://example.invalid/"+id {
			t.Fatalf("replacement lost new URL for %s", id)
		}
	}
}

func TestNamedWebhookRenameAllowsExistingUnconfiguredDestination(t *testing.T) {
	p := setupSymbolPanel(t)
	p.cfg.Endpoints = []config.Endpoint{{ID: "default", Name: "原有通知", URLEnv: p.cfg.Webhook.URLEnv, HeadersEnv: p.cfg.Webhook.HeadersEnv}}
	p.secrets[p.cfg.Webhook.URLEnv] = ""
	w := directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": p.revision, "webhooks": []any{map[string]any{"id": "default", "name": "稍后配置"}}})))
	if w.Code != 200 {
		t.Fatalf("rename unconfigured=%d %s", w.Code, w.Body.String())
	}
	if p.webhooksForm()[0].Configured {
		t.Fatal("unconfigured destination became configured")
	}
}

func TestNamedWebhookSaveAndPrivateReadModel(t *testing.T) {
	p := setupSymbolPanel(t)
	before := p.revision
	body := string(mustJSON(map[string]any{"revision": before, "webhooks": []any{map[string]any{"id": "desk-a", "name": " 值班 A ", "url": "https://example.invalid/PRIVATE?token=SECRET", "headers": map[string]string{"Authorization": "Bearer PRIVATE"}}}}))
	w := directAlertAPI(p, p.saveWebhooks, body)
	if w.Code != 200 {
		t.Fatalf("save got %d: %s", w.Code, w.Body.String())
	}
	if p.revision == before {
		t.Fatal("save did not advance revision")
	}
	forms := p.webhooksForm()
	raw, err := json.Marshal(forms)
	if err != nil {
		t.Fatal(err)
	}
	if len(forms) != 1 || forms[0].Name != "值班 A" || !forms[0].Configured || !forms[0].HeadersConfigured {
		t.Fatalf("bad read model: %s", raw)
	}
	for _, secret := range []string{"PRIVATE", "SECRET", "example.invalid", "MARKET_WEBHOOK_", "url_env", "headers_env", `"url"`, `"headers"`} {
		if strings.Contains(string(raw), secret) || strings.Contains(w.Body.String(), secret) {
			t.Fatalf("secret leaked: %s", raw)
		}
	}
	cfg, secrets, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.Endpoints) != 1 || secrets[cfg.Endpoints[0].URLEnv] != "https://example.invalid/PRIVATE?token=SECRET" {
		t.Fatal("endpoint did not persist")
	}
}
