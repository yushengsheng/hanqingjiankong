package webpanel

import (
	"bytes"
	"encoding/json"
	"os"
	"slices"
	"testing"

	"marketwatch/internal/config"
)

func deskAlert(t *testing.T, p *Panel, symbol string) SymbolAlertForm {
	t.Helper()
	var alert SymbolAlertForm
	if err := json.Unmarshal([]byte(alertFixtureBody(p, "binance", symbol, "desk")), &alert); err != nil {
		t.Fatal(err)
	}
	return alert
}

func TestBatchPausesIndividualRulesAndKeepsWatchlist(t *testing.T) {
	p := savedDeskFixture(t)
	cookie, csrf := login(t, p)
	if w := directAlertAPI(p, p.saveSymbolAlerts, alertFixtureBody(p, "binance", "ETHUSDT", "desk")); w.Code != 200 {
		t.Fatal("fixture not saved")
	}
	apply := p.opt.Apply
	commits := 0
	p.opt.Apply = func(cfg config.Config, values map[string]string, commit func() error) error {
		commits++
		return apply(cfg, values, commit)
	}
	btc := deskAlert(t, p, "btc/usdt")
	second := btc.Strategies[0]
	second.ID, second.Direction = "fall", "down"
	btc.Strategies[0].Paused = true
	btc.Strategies = append(btc.Strategies, second)
	stock := deskAlert(t, p, "nvda")
	stock.Market = "alpaca"
	batch := func() string {
		return string(mustJSON(map[string]any{"revision": p.revision, "alerts": []SymbolAlertForm{btc, stock}, "add_to_watchlist": true}))
	}
	first := batch()
	if w := request(p, "POST", "/api/alert-batch", first, cookie, csrf); w.Code != 200 || commits != 1 {
		t.Fatalf("save: HTTP %d, commits %d", w.Code, commits)
	}
	if w := request(p, "POST", "/api/alert-batch", first, cookie, csrf); w.Code != 409 || commits != 1 {
		t.Fatal("stale batch applied")
	}
	saved, _, err := LoadManaged(p.opt.StatePath, config.Config{})
	if err != nil || len(saved.Rules) != 3 || saved.Rules[0].Symbol != "ETHUSDT" ||
		saved.Rules[1].Symbol != "BTCUSDT" || saved.Rules[1].Direction != "down" || saved.Rules[2].Symbol != "NVDA" {
		t.Fatal("wrong active rules after restarting")
	}
	if len(saved.Alerts) != 3 || !saved.Alerts[1].Strategies[0].Paused || !p.publicSettings().Alerts[1].Strategies[0].Paused {
		t.Fatal("paused rule missing from storage or public settings")
	}
	btc.Strategies[0].Paused = false
	stock.Strategies = []AlertStrategyForm{}
	if w := request(p, "POST", "/api/alert-batch", batch(), cookie, csrf); w.Code != 200 || commits != 2 {
		t.Fatal("resume and delete did not commit together")
	}
	if !slices.Equal(p.cfg.Markets.Alpaca.Symbols, []string{"AAPL", "NVDA"}) || len(p.cfg.Alerts) != 2 ||
		len(p.cfg.Rules) != 3 || p.cfg.Rules[1].Direction != "up" || p.cfg.Rules[2] != saved.Rules[1] {
		t.Fatal("resume or delete changed an unrelated condition or watch entry")
	}
}

func TestAlertChangesRejectPartialWrites(t *testing.T) {
	p := savedDeskFixture(t)
	rev := p.revision
	before, err := os.ReadFile(p.opt.StatePath)
	if err != nil {
		t.Fatal("cannot access fixture")
	}
	first := deskAlert(t, p, "SOLUSDT")
	invalid := deskAlert(t, p, "ETHUSDT")
	invalid.Strategies[0].Paused = true
	invalid.Strategies[0].Threshold = 0
	p.opt.Apply = func(config.Config, map[string]string, func() error) error {
		t.Fatal("rejected change reached runtime")
		return nil
	}
	for _, changes := range [][]SymbolAlertForm{
		{},
		{first, deskAlert(t, p, "sol/usdt")},
		{first, invalid},
		{first, {Market: "binance", Symbol: "ETHUSDT"}},
		{first, {Market: "binance", Symbol: "DOGEUSDT", Strategies: []AlertStrategyForm{}}},
	} {
		payload := mustJSON(map[string]any{"revision": rev, "alerts": changes, "add_to_watchlist": true})
		if w := directAlertAPI(p, p.saveAlertBatch, string(payload)); w.Code != 400 {
			t.Fatalf("invalid batch HTTP %d", w.Code)
		}
	}
	badTemplate := AlertTemplateForm{ID: "example", Name: " 短线 ", Strategies: invalid.Strategies}
	payload := mustJSON(map[string]any{"revision": rev, "market": first.Market, "symbol": first.Symbol, "strategies": first.Strategies, "add_to_watchlist": true, "save_template": badTemplate})
	if w := directAlertAPI(p, p.saveSymbolAlerts, string(payload)); w.Code != 400 {
		t.Fatal("invalid template saved with alert")
	}
	after, err := os.ReadFile(p.opt.StatePath)
	if err != nil || !bytes.Equal(before, after) || p.revision != rev || len(p.cfg.Alerts) != 0 ||
		len(p.cfg.Templates) != 0 || len(p.cfg.Markets.Binance.Symbols) != 2 {
		t.Fatal("rejected change affected saved state")
	}
}

func TestSaveAlertWithIndependentTemplate(t *testing.T) {
	p := savedDeskFixture(t)
	a := deskAlert(t, p, "SOLUSDT")
	tpl := AlertTemplateForm{ID: "short", Name: "  短线  ", Strategies: a.Strategies}
	save := func() int {
		payload := mustJSON(map[string]any{"revision": p.revision, "market": a.Market, "symbol": a.Symbol, "strategies": a.Strategies, "add_to_watchlist": true, "save_template": tpl})
		return directAlertAPI(p, p.saveSymbolAlerts, string(payload)).Code
	}
	if save() != 200 || len(p.cfg.Rules) != 1 || len(p.cfg.Templates) != 1 || p.cfg.Templates[0].Name != "短线" {
		t.Fatal("alert and template not committed together")
	}
	tpl.Strategies[0].Threshold = 8
	if save() != 400 {
		t.Fatal("save as template overwrote an existing ID")
	}
	payload := mustJSON(map[string]any{"revision": p.revision, "templates": []AlertTemplateForm{tpl}})
	if w := directAlertAPI(p, p.saveAlertTemplates, string(payload)); w.Code != 200 ||
		p.cfg.Rules[0].Threshold != 5 || p.cfg.Templates[0].Strategies[0].Threshold != 8 {
		t.Fatal("editing template changed alert")
	}
}

func TestDefaultWebhookSurvivesOlderClientsAndClearsOnDeletion(t *testing.T) {
	p := savedDeskFixture(t)
	settings := p.publicSettings()
	settings.DefaultWebhookID = "missing"
	if w := directAlertAPI(p, p.save, string(mustJSON(settings))); w.Code != 400 || p.cfg.DefaultWebhookID != "" {
		t.Fatal("unknown default accepted")
	}
	settings.DefaultWebhookID = "desk"
	if w := directAlertAPI(p, p.save, string(mustJSON(settings))); w.Code != 200 || p.publicSettings().DefaultWebhookID != "desk" {
		t.Fatal("default not saved")
	}
	partial := mustJSON(map[string]any{"revision": p.revision, "poll_interval": "15s", "dry_run": p.cfg.DryRun, "markets": settings.Markets})
	if w := directAlertAPI(p, p.save, string(partial)); w.Code != 200 || p.cfg.DefaultWebhookID != "desk" {
		t.Fatal("omitting field erased default")
	}
	saved, _, err := LoadManaged(p.opt.StatePath, config.Config{})
	if err != nil || saved.DefaultWebhookID != "desk" {
		t.Fatal("default lost on reload")
	}
	for _, id := range []string{"", "desk"} {
		current := p.publicSettings()
		current.DefaultWebhookID = id
		if w := directAlertAPI(p, p.save, string(mustJSON(current))); w.Code != 200 || p.cfg.DefaultWebhookID != id {
			t.Fatal("explicit change of default not applied")
		}
	}
	payload := mustJSON(map[string]any{"revision": p.revision, "webhooks": []any{}})
	if w := directAlertAPI(p, p.saveWebhooks, string(payload)); w.Code != 200 || p.publicSettings().DefaultWebhookID != "" {
		t.Fatal("default not cleared on deletion")
	}
}
