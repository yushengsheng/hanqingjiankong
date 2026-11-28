package webpanel

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Copying is a UI draft operation: the normal API saves only the chosen target.
func TestCopiedAlertConditionsRemainInstrumentScoped(t *testing.T) {
	p := savedDeskFixture(t)
	source := alertFixtureBody(p, "binance", "BTCUSDT", "desk")
	if w := directAlertAPI(p, p.saveSymbolAlerts, source); w.Code != 200 {
		t.Fatalf("source: %d", w.Code)
	}
	saved := p.symbolAlertsForm()
	originalSource := saved[0]
	originalSecrets := cloneSecrets(p.secrets)
	originalMarkets := *p.cfg.Markets
	originalMode := p.cfg.DryRun
	sourceRuleID := p.cfg.Rules[0].ID
	for _, target := range []struct{ market, symbol string }{{"binance", "ETHUSDT"}, {"alpaca", "AAPL"}} {
		payload := map[string]any{"revision": p.revision, "market": target.market, "symbol": target.symbol, "strategies": originalSource.Strategies}
		if w := directAlertAPI(p, p.saveSymbolAlerts, string(mustJSON(payload))); w.Code != 200 {
			t.Fatalf("copy to %s: %d", target.symbol, w.Code)
		}
	}
	forms := p.symbolAlertsForm()
	if len(forms) != 3 {
		t.Fatalf("saved alerts %d", len(forms))
	}
	for _, form := range forms {
		if !reflect.DeepEqual(form.Strategies, originalSource.Strategies) {
			t.Fatalf("copy changed fields for %s", form.Symbol)
		}
	}
	if !reflect.DeepEqual(originalSecrets, p.secrets) || !reflect.DeepEqual(originalMarkets, *p.cfg.Markets) || p.cfg.DryRun != originalMode {
		t.Fatal("copy changed secrets, watchlists or mode")
	}
	ids := map[string]bool{}
	for _, r := range p.cfg.Rules {
		if ids[r.ID] {
			t.Fatal("same copied strategy shared instrument state identity")
		}
		ids[r.ID] = true
		if r.Symbol == "BTCUSDT" && r.ID != sourceRuleID {
			t.Fatal("source rule identity changed")
		}
		if r.WebhookID != "desk" {
			t.Fatal("copy changed notification route")
		}
	}
	copied := forms[1].Strategies
	copied[0].Threshold = 9
	payload := map[string]any{"revision": p.revision, "market": forms[1].Market, "symbol": forms[1].Symbol, "strategies": copied}
	if w := directAlertAPI(p, p.saveSymbolAlerts, string(mustJSON(payload))); w.Code != 200 {
		t.Fatalf("edit target: %d", w.Code)
	}
	for _, form := range p.symbolAlertsForm() {
		if form.Symbol == "BTCUSDT" && !reflect.DeepEqual(form, originalSource) {
			t.Fatal("target edit mutated source")
		}
	}
	// GET exposes only safe named references, not secret destination data.
	raw, _ := json.Marshal(p.publicSettings())
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc["alerts"]) == 0 {
		t.Fatal("copied policies missing from readback")
	}
}
