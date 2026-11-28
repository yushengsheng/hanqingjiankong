package webpanel

import (
	"encoding/json"
	"testing"
)

func TestMarketWatchlistUnifiedStrategyAPI(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	w := request(p, "GET", "/api/settings", "", cookie, "")
	var doc map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	markets, ok := doc["markets"].(map[string]any)
	if !ok {
		t.Fatalf("expected separated watchlists and strategies, got %s", w.Body.String())
	}
	if _, exists := doc["rules"]; exists {
		t.Fatal("flat per-symbol rules still exposed")
	}
	crypto := markets["binance"].(map[string]any)
	stocks := markets["alpaca"].(map[string]any)
	if len(crypto["symbols"].([]any)) != 1 || len(crypto["strategies"].([]any)) != 1 {
		t.Fatal("legacy crypto migration lost strategy")
	}
	if len(stocks["symbols"].([]any)) != 0 {
		t.Fatal("crypto migrated into stocks")
	}
	crypto["symbols"] = []string{"BTCUSDT", "ETHUSDT"}
	w = request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("save grouped %d %s", w.Code, w.Body.String())
	}
	if len(p.cfg.Rules) != 2 {
		t.Fatalf("one strategy should apply to2symbols, rules%+v", p.cfg.Rules)
	}
}
func TestEmptyPoolsSaveAndRestoreGroupedSettings(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	if doc.Markets == nil {
		t.Fatal("missing markets")
	}
	doc.Markets.Binance.Symbols = []string{}
	doc.Markets.Alpaca.Symbols = []string{}
	doc.DryRun = false
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("idle watchlist save %d %s", w.Code, w.Body.String())
	}
	if len(p.cfg.Rules) != 0 {
		t.Fatal("empty symbols still monitored")
	}
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Markets == nil || len(cfg.Rules) != 0 {
		t.Fatal("grouped idle state not persisted")
	}
}

func TestStockStrategyAndCryptoStrategyStaySeparate(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	if doc.Markets == nil {
		t.Fatal("missing markets")
	}
	crypto := doc.Markets.Binance.Strategies[0]
	crypto.ID = "crypto-1h"
	crypto.Threshold = 8
	stock := crypto
	stock.ID = "stock-1h"
	stock.Threshold = 2
	doc.Markets = &MarketsForm{Binance: MarketForm{Symbols: []string{"BTCUSDT", "ETHUSDT"}, Strategies: []StrategyForm{crypto}}, Alpaca: MarketForm{Symbols: []string{"AAPL", "NVDA"}, Strategies: []StrategyForm{stock}}}
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("market save %d %s", w.Code, w.Body.String())
	}
	if len(p.cfg.Rules) != 4 {
		t.Fatalf("expanded count %d", len(p.cfg.Rules))
	}
	for _, r := range p.cfg.Rules {
		if r.Market == "binance" && r.Threshold != 8 || r.Market == "alpaca" && r.Threshold != 2 {
			t.Fatalf("market strategy leaked %+v", r)
		}
	}
	w = request(p, "GET", "/api/settings", "", cookie, "")
	var loaded Settings
	if err := json.Unmarshal(w.Body.Bytes(), &loaded); err != nil {
		t.Fatal(err)
	}
	if loaded.Markets.Binance.Strategies[0].Threshold != 8 || loaded.Markets.Alpaca.Strategies[0].Threshold != 2 {
		t.Fatal("public settings cross-market thresholds")
	}
	restored, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Markets == nil || restored.Markets.Binance.Strategies[0].Threshold != 8 || restored.Markets.Alpaca.Strategies[0].Threshold != 2 || len(restored.Rules) != 4 {
		t.Fatal("restart lost independent market strategies")
	}
}

func TestOldPanelCannotOverwriteGroupedSettings(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	w := request(p, "POST", "/api/settings", `{"revision":"`+p.revision+`","poll_interval":"30s","dry_run":true,"rules":[]}`, cookie, csrf)
	if w.Code != 400 {
		t.Fatalf("legacy write must require refresh, status%d", w.Code)
	}
}
