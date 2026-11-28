package webpanel

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestSettingsReportsAndPreservesEquitySource(t *testing.T) {
	p := setupSymbolPanel(t)
	p.cfg.EquitySource = "binance_futures"
	cookie, csrf := login(t, p)
	w := request(p, "GET", "/api/settings", "", cookie, "")
	var doc map[string]any
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &doc) != nil || doc["equity_source"] != "binance_futures" {
		t.Fatalf("source missing: %s", w.Body.String())
	}
	doc["equity_source"] = "alpaca"
	w = request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var saved map[string]any
	if json.Unmarshal(w.Body.Bytes(), &saved) != nil || saved["equity_source"] != "binance_futures" {
		t.Fatalf("save response did not report effective source: %s", w.Body.String())
	}
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil || cfg.EquitySource != "binance_futures" {
		t.Fatalf("browser overwrote server source: %s %v", cfg.EquitySource, err)
	}
}

func TestFuturesStockAliasesAllTypedAPIsShareKeysAndKeepSecrets(t *testing.T) {
	p := savedDeskFixture(t)
	p.cfg.EquitySource = "binance_futures"
	before := cloneSecrets(p.secrets)
	cookie, csrf := login(t, p)
	aliases := []string{"QQQ", "qqq", "QQQUSDT", "qqq/usdt", "QQQ USDT", "QQQ-USDT", "ｑｑｑ／ｕｓｄｔ"}
	doc := p.publicSettings()
	doc.Markets.Alpaca.Symbols = aliases
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("settings: %d %s", w.Code, w.Body.String())
	}
	if got := p.cfg.Markets.Alpaca.Symbols; !reflect.DeepEqual(got, []string{"QQQ"}) {
		t.Fatalf("settings keys: %v", got)
	}
	for _, alias := range aliases {
		w = request(p, "POST", "/api/watchlist", string(mustJSON(map[string]any{"revision": p.revision, "market": "alpaca", "symbols": []string{alias}})), cookie, csrf)
		if w.Code != 200 {
			t.Fatalf("watchlist %q: %d %s", alias, w.Code, w.Body.String())
		}
		w = request(p, "POST", "/api/symbol-alerts", alertFixtureBody(p, "alpaca", alias, "desk"), cookie, csrf)
		if w.Code != 200 {
			t.Fatalf("alert %q: %d %s", alias, w.Code, w.Body.String())
		}
		if p.cfg.Markets.Alpaca.Symbols[0] != "QQQ" || len(*p.cfg.Alerts) != 1 || (*p.cfg.Alerts)[0].Symbol != "QQQ" {
			t.Fatal("typed APIs disagreed on stock key")
		}
	}
	cfg, secrets, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil || cfg.EquitySource != "binance_futures" || !reflect.DeepEqual(secrets, before) {
		t.Fatalf("source/secrets changed %v", err)
	}
}

func TestFuturesStockAlertWithoutAlpacaKeyHasNoCredentialNotice(t *testing.T) {
	p := savedDeskFixture(t)
	p.cfg.EquitySource = "binance_futures"
	p.secrets[p.cfg.Alpaca.KeyEnv] = ""
	p.secrets[p.cfg.Alpaca.SecretEnv] = ""
	w := directAlertAPI(p, p.saveSymbolAlerts, alertFixtureBody(p, "alpaca", "AAPL", "desk"))
	if w.Code != 200 || strings.Contains(w.Body.String(), "credentials_required") {
		t.Fatalf("public feed requires credentials: %d %s", w.Code, w.Body.String())
	}
}
