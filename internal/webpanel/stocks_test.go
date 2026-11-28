package webpanel

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestStockSourceTypedAliasDoesNotStripRealTickerSuffix(t *testing.T) {
	got := normalizeMarketSymbols([]string{"qqq/usdt", "QQQ", "one", "ONE", "QQQUSDT", "USDT"}, "alpaca", "binance_stocks")
	if !reflect.DeepEqual(got, []string{"QQQ", "ONE", "QQQUSDT", "USDT"}) {
		t.Fatalf("unsafe stock aliases: %v", got)
	}
}

func TestStockSettingsAndAlertSavePreserveSourceSecretsMode(t *testing.T) {
	p := savedDeskFixture(t)
	p.cfg.EquitySource = "binance_stocks"
	p.secrets[p.cfg.Alpaca.KeyEnv] = ""
	p.secrets[p.cfg.Alpaca.SecretEnv] = ""
	before := cloneSecrets(p.secrets)
	mode := p.cfg.DryRun
	cookie, csrf := login(t, p)
	w := request(p, "GET", "/api/settings", "", cookie, "")
	var doc Settings
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &doc) != nil || doc.EquitySource != "binance_stocks" {
		t.Fatalf("source: %s", w.Body.String())
	}
	doc.EquitySource = "alpaca"
	doc.PollInterval = "31s"
	w = request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"equity_source":"binance_stocks"`) {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	w = directAlertAPI(p, p.saveSymbolAlerts, alertFixtureBody(p, "alpaca", "AAPL", "desk"))
	if w.Code != 200 || strings.Contains(w.Body.String(), "credentials_required") {
		t.Fatalf("stock requires Alpaca: %d %s", w.Code, w.Body.String())
	}
	cfg, secrets, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil || cfg.EquitySource != "binance_stocks" || cfg.DryRun != mode || !reflect.DeepEqual(secrets, before) {
		t.Fatalf("source/mode/secrets changed: %v", err)
	}
}
