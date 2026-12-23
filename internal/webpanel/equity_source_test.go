package webpanel

import (
	"encoding/json"
	"reflect"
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
		if p.cfg.Markets.Alpaca.Symbols[0] != "QQQ" || len(p.cfg.Alerts) != 1 || p.cfg.Alerts[0].Symbol != "QQQ" {
			t.Fatal("typed APIs disagreed on stock key")
		}
	}
	cfg, secrets, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil || cfg.EquitySource != "binance_futures" || !reflect.DeepEqual(secrets, before) {
		t.Fatalf("source/secrets changed %v", err)
	}
}

func TestFuturesStockAlertSave(t *testing.T) {
	p := savedDeskFixture(t)
	p.cfg.EquitySource = "binance_futures"
	w := directAlertAPI(p, p.saveSymbolAlerts, alertFixtureBody(p, "alpaca", "AAPL", "desk"))
	if w.Code != 200 {
		t.Fatalf("public feed requires credentials: %d %s", w.Code, w.Body.String())
	}
}

func TestExistingSymbolsTakePriorityOverInputAliases(t *testing.T) {
	p := savedDeskFixture(t)
	p.cfg.EquitySource = "binance_futures"
	stocks := []string{"QQQ", "QQQUSDT"}
	crypto := []string{"BTCUSDT", "BTC-USDT"}
	p.cfg.Markets.Alpaca.Symbols = stocks
	p.cfg.Markets.Binance.Symbols = crypto
	cookie, csrf := login(t, p)
	post := func(path, body string) {
		t.Helper()
		if w := request(p, "POST", path, body, cookie, csrf); w.Code != 200 {
			t.Fatalf("%s returned %d", path, w.Code)
		}
	}
	post("/api/settings", string(mustJSON(p.publicSettings())))
	if !reflect.DeepEqual(p.cfg.Markets.Alpaca.Symbols, stocks) || !reflect.DeepEqual(p.cfg.Markets.Binance.Symbols, crypto) {
		t.Fatal("settings renamed an existing symbol")
	}
	for _, symbol := range stocks {
		post("/api/symbol-alerts", alertFixtureBody(p, "alpaca", symbol, "desk"))
	}
	post("/api/watchlist", string(mustJSON(map[string]any{"revision": p.revision, "market": "alpaca", "symbols": stocks})))
	if len(p.cfg.Alerts) != 2 {
		t.Fatal("watchlist collapsed two distinct symbols")
	}
	post("/api/symbol-alerts", string(mustJSON(map[string]any{"revision": p.revision, "market": "alpaca", "symbol": "QQQUSDT", "strategies": []any{}})))
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil || len(cfg.Alerts) != 1 || cfg.Alerts[0].Symbol != "QQQ" || len(cfg.Rules) != 1 || cfg.Rules[0].Symbol != "QQQ" {
		t.Fatal("clearing an alert affected the other symbol")
	}
}
