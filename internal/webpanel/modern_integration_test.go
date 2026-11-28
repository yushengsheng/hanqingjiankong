package webpanel

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"marketwatch/internal/config"
)

func TestModernWatchlistRemovalDeletesOnlyItsAlerts(t *testing.T) {
	p, _ := setupPanel(t)
	modern, err := config.UpgradeToSymbolAlerts(p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	modern.Markets.Binance.Symbols = []string{"BTCUSDT", "ETHUSDT"}
	s := config.Strategy{ID: "mine", Window: 3600000000000, Threshold: 5, Direction: "both", Cooldown: 3600000000000, ResetRatio: .8, AnchorTolerance: 120000000000, MaxPriceAge: 120000000000}
	modern, err = config.WithAlerts(modern, []config.SymbolAlert{{Market: "binance", Symbol: "BTCUSDT", Strategies: []config.AlertStrategy{{Strategy: s, WebhookID: "default"}}}, {Market: "binance", Symbol: "ETHUSDT", Strategies: []config.AlertStrategy{{Strategy: s, WebhookID: "default"}}}}, modern.Endpoints)
	if err != nil {
		t.Fatal(err)
	}
	p.cfg = modern
	p.secrets[modern.Webhook.URLEnv] = "https://example.invalid/Secret?token=CaseSensitive"
	beforeSecrets := cloneSecrets(p.secrets)
	cookie, csrf := login(t, p)
	w := request(p, "POST", "/api/watchlist", string(mustJSON(map[string]any{"revision": p.revision, "market": "binance", "symbols": []string{"ETHUSDT"}})), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("remove independent symbol failed %d %s", w.Code, w.Body.String())
	}
	if p.cfg.Alerts == nil || len(*p.cfg.Alerts) != 1 || (*p.cfg.Alerts)[0].Symbol != "ETHUSDT" {
		t.Fatal("removing BTC did not remove only BTC alert")
	}
	if len(p.cfg.Rules) != 1 || p.cfg.Rules[0].Symbol != "ETHUSDT" || !reflect.DeepEqual(beforeSecrets, p.secrets) {
		t.Fatal("removal changed unrelated configuration")
	}
	w = request(p, "GET", "/api/settings", "", cookie, "")
	var doc map[string]json.RawMessage
	if err = json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc["alerts"]) == 0 || len(doc["webhooks"]) == 0 {
		t.Fatal("modern public settings must include per-symbol alerts and named Webhooks")
	}
	if strings.Contains(w.Body.String(), "CaseSensitive") || strings.Contains(w.Body.String(), modern.Webhook.URLEnv) {
		t.Fatal("public settings leaked secret or environment names")
	}
}

func TestModernNamedSecretsReloadAndLengthValidation(t *testing.T) {
	p, _ := setupPanel(t)
	modern, err := config.UpgradeToSymbolAlerts(p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	modern.Endpoints = append(modern.Endpoints, config.Endpoint{ID: "second", Name: "第二个通知", URLEnv: "SECOND_NOTIFY_URL", HeadersEnv: "SECOND_NOTIFY_HEADERS"})
	modern, err = config.WithAlerts(modern, []config.SymbolAlert{}, modern.Endpoints)
	if err != nil {
		t.Fatal(err)
	}
	secrets := cloneSecrets(p.secrets)
	secrets["SECOND_NOTIFY_URL"] = "https://example.invalid/Secret?key=ExactCase"
	secrets["SECOND_NOTIFY_HEADERS"] = `{"Authorization":"Bearer ExactCase"}`
	canonical, err := config.Marshal(modern)
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(savedState{Version: 1, Config: string(canonical), Secrets: secrets})
	if err != nil {
		t.Fatal(err)
	}
	if err = atomicWrite(p.opt.StatePath, data); err != nil {
		t.Fatal(err)
	}
	restored, ss, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatalf("named secrets do not survive restart: %v", err)
	}
	if len(restored.Endpoints) != 2 || !reflect.DeepEqual(ss, secrets) {
		t.Fatal("named endpoint persistence mismatch")
	}
	ss["SECOND_NOTIFY_URL"] = strings.Repeat("x", maxWebhookURLBytes+1)
	if validateSecretLengths(restored, ss) == nil {
		t.Fatal("new endpoint URL escaped length limit")
	}
}
