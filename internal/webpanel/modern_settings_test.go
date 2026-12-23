package webpanel

import (
	"encoding/json"
	"reflect"
	"testing"

	"marketwatch/internal/config"
)

func TestModernGlobalSettingsCannotOverwritePerSymbolRoutes(t *testing.T) {
	p, _ := setupPanel(t)
	cfg := p.cfg
	s := config.Strategy{ID: "one", Window: 3600000000000, Threshold: 5, Direction: "both", Cooldown: 3600000000000, ResetRatio: .8, AnchorTolerance: 120000000000, MaxPriceAge: 120000000000}
	cfg, err := config.WithAlerts(cfg, []config.SymbolAlert{{Market: "binance", Symbol: "BTCUSDT", Strategies: []config.AlertStrategy{{Strategy: s, WebhookID: "default"}}}}, cfg.Endpoints)
	if err != nil {
		t.Fatal(err)
	}
	p.cfg = cfg
	p.secrets[cfg.Endpoints[0].URLEnv] = "https://example.invalid/retained"
	cookie, csrf := login(t, p)
	before := p.publicSettings()
	secrets := cloneSecrets(p.secrets)
	doc := p.publicSettings()
	doc.PollInterval = "31s"
	doc.Alerts = []SymbolAlertForm{}
	doc.Webhooks = []WebhookForm{}
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("global setting update failed %d %s", w.Code, w.Body.String())
	}
	w = request(p, "GET", "/api/settings", "", cookie, "")
	var after Settings
	if err = json.Unmarshal(w.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if after.PollInterval != "31s" || !reflect.DeepEqual(after.Alerts, before.Alerts) || !reflect.DeepEqual(after.Webhooks, before.Webhooks) || !reflect.DeepEqual(p.secrets, secrets) {
		t.Fatal("global settings changed separately saved alert/destination state")
	}
}

func TestSettingsRequireExplicitSwitchToLiveDelivery(t *testing.T) {
	p := savedDeskFixture(t)
	p.cfg.DryRun = true
	for _, test := range []struct {
		name  string
		value any
		dry   bool
	}{
		{"omitted", nil, true}, {"null", nil, true}, {"explicit", false, false},
	} {
		doc := p.publicSettings()
		body := map[string]any{"revision": doc.Revision, "markets": doc.Markets, "poll_interval": doc.PollInterval}
		if test.name != "omitted" {
			body["dry_run"] = test.value
		}
		w := directAlertAPI(p, p.save, string(mustJSON(body)))
		if w.Code != 200 || p.cfg.DryRun != test.dry {
			t.Fatalf("%s dry_run: status %d, dry %t", test.name, w.Code, p.cfg.DryRun)
		}
	}
}
