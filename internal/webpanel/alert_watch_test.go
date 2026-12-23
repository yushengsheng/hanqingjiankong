package webpanel

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"marketwatch/internal/config"
)

func watchAlertBody(p *Panel, market, symbol string) string {
	return strings.Replace(alertFixtureBody(p, market, symbol, "desk"), "{", `{"add_to_watchlist":true,`, 1)
}

func TestAlertWatchCommit(t *testing.T) {
	p := savedDeskFixture(t)
	p.cfg.EquitySource = "binance_stocks"
	apply := p.opt.Apply
	commits := 0
	p.opt.Apply = func(cfg config.Config, secrets map[string]string, persist func() error) error {
		commits++
		return apply(cfg, secrets, persist)
	}
	for i, tc := range []struct{ market, symbol string }{
		{"binance", "Ｓｏｌ / usdt"},
		{"alpaca", "nvda/usdt"},
		{"binance", "SOLUSDT"},
	} {
		w := directAlertAPI(p, p.saveSymbolAlerts, watchAlertBody(p, tc.market, tc.symbol))
		if w.Code != http.StatusOK || commits != i+1 {
			t.Fatalf("save %d: status %d, applies %d", i, w.Code, commits)
		}
	}
	saved, _, err := LoadManaged(p.opt.StatePath, config.Config{})
	if err != nil {
		t.Fatal("cannot load committed configuration")
	}
	for _, cfg := range []config.Config{saved, p.cfg} {
		if !slices.Equal(cfg.Markets.Binance.Symbols, []string{"BTCUSDT", "ETHUSDT", "SOLUSDT"}) ||
			!slices.Equal(cfg.Markets.Alpaca.Symbols, []string{"AAPL", "NVDA"}) {
			t.Fatal("watchlists not independently normalized and deduplicated")
		}
		if len(cfg.Rules) != 2 || len(cfg.Alerts) != 2 {
			t.Fatal("alerts and observations must persist together")
		}
		got := map[string]string{}
		for _, rule := range cfg.Rules {
			got[rule.Market+"/"+rule.Symbol] = rule.WebhookID
		}
		if got["binance/SOLUSDT"] != "desk" || got["alpaca/NVDA"] != "desk" {
			t.Fatal("wrong alert destination or instrument")
		}
	}
}

func TestAlertWatchRejectsWithoutPartialSave(t *testing.T) {
	p := savedDeskFixture(t)
	before, err := os.ReadFile(p.opt.StatePath)
	if err != nil {
		t.Fatal("missing original configuration")
	}
	rev := p.revision
	rejectSave := func(body string, status int) {
		t.Helper()
		cfg, err := config.Marshal(p.cfg)
		if err != nil {
			t.Fatal("invalid test configuration")
		}
		w := directAlertAPI(p, p.saveSymbolAlerts, body)
		if w.Code != status {
			t.Fatalf("expected %d, got %d", status, w.Code)
		}
		after, err := os.ReadFile(p.opt.StatePath)
		if err != nil || !bytes.Equal(before, after) {
			t.Fatal("rejected change reached disk")
		}
		now, err := config.Marshal(p.cfg)
		if err != nil || !bytes.Equal(cfg, now) || p.revision != rev {
			t.Fatal("rejected change affected in-memory settings")
		}
	}
	valid := watchAlertBody(p, "binance", "SOLUSDT")
	rejectSave(alertFixtureBody(p, "binance", "SOLUSDT", "desk"), 400)
	rejectSave(strings.Replace(valid, `"add_to_watchlist":true`, `"add_to_watchlist":false`, 1), 400)
	rejectSave(strings.Replace(valid, rev, "stale", 1), 409)
	rejectSave(strings.Replace(valid, `"threshold_percent":5`, `"threshold_percent":0`, 1), 400)
	rejectSave(strings.Replace(valid, `"webhook_id":"desk"`, `"webhook_id":"unknown"`, 1), 400)
	rejectSave(watchAlertBody(p, "binance", "BAD!"), 400)
	rejectSave(watchAlertBody(p, "other", "SOLUSDT"), 400)
	rejectSave(`{"revision":"`+rev+`","market":"binance","symbol":"SOLUSDT","strategies":[],"add_to_watchlist":true}`, 400)

	group := &p.cfg.Markets.Binance
	original := group.Symbols
	for len(group.Symbols) < 100 {
		group.Symbols = append(group.Symbols, fmt.Sprintf("TEST%d", len(group.Symbols)))
	}
	rejectSave(valid, 400)
	group.Symbols = original
	p.opt.Apply = func(config.Config, map[string]string, func() error) error { return errors.New("apply failed") }
	rejectSave(valid, 400)
}
