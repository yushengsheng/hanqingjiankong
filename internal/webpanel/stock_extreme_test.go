package webpanel

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestStockExtremeSymbolsRoute(t *testing.T) {
	p := setupSymbolPanel(t)
	if w := request(p, "GET", "/api/stock-extreme-symbols", "", nil, ""); w.Code != 401 {
		t.Fatalf("public stock catalog route: %d", w.Code)
	}
	cookie, _ := login(t, p)
	p.opt.StockSymbols = func(q string, offset, limit int) any {
		if q != "BRK/B" || offset != 10 || limit != 20 {
			t.Fatalf("unexpected query forwarded: %q %d %d", q, offset, limit)
		}
		return map[string]any{"total": 11, "items": []map[string]any{{"symbol": "BRK/B", "state": "unavailable"}}}
	}
	for _, query := range []string{"limit=201", "offset=-1", "offset=", "q=SPY&q=XLF", "extra=1"} {
		if w := request(p, "GET", "/api/stock-extreme-symbols?"+query, "", cookie, ""); w.Code != 400 {
			t.Fatalf("invalid query %q returned %d", query, w.Code)
		}
	}
	w := request(p, "GET", "/api/stock-extreme-symbols?q=BRK%2FB&offset=10&limit=20", "", cookie, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"symbol":"BRK/B"`) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("failed private catalog read: %d %s", w.Code, w.Body.String())
	}
}

func TestStockExtremeSettingsAreIndependent(t *testing.T) {
	p := setupSymbolPanel(t)
	cookie, csrf := login(t, p)
	write := func(fields map[string]any) int {
		fields["revision"] = p.revision
		return request(p, "POST", "/api/extreme-settings", string(mustJSON(fields)), cookie, csrf).Code
	}
	before := *p.publicSettings().Extreme
	if got := write(map[string]any{"market": "binance_stocks", "section": "thresholds", "threshold_5m": 1.5, "threshold_1h": 5, "threshold_4h": 8, "threshold_24h": 12}); got != 200 {
		t.Fatalf("stock threshold settings returned %d", got)
	}
	verify := func(notify bool) {
		got := request(p, "GET", "/api/settings", "", cookie, "")
		var view struct {
			Stocks map[string]any `json:"stock_extreme"`
		}
		if err := json.Unmarshal(got.Body.Bytes(), &view); err != nil || view.Stocks["threshold_5m"] != 1.5 || view.Stocks["notify_wechat"] != notify || view.Stocks["enabled"] != true {
			t.Fatalf("wrong stock settings: %+v (%v)", view.Stocks, err)
		}
	}
	verify(false)
	if got := write(map[string]any{"market": "binance_stocks", "section": "notifications", "notify_wechat": true}); got != 200 {
		t.Fatalf("stock notification settings returned %d", got)
	}
	if got := write(map[string]any{"market": "binance_stocks", "section": "notifications", "notify_wechat": false, "threshold_5m": 0}); got != 400 {
		t.Fatalf("mixed write returned %d", got)
	}
	if *p.publicSettings().Extreme != before {
		t.Fatal("stock edit changed existing crypto settings")
	}
	if got := write(map[string]any{"market": "binance", "section": "notifications", "notify_wechat": false}); got != 200 || p.publicSettings().Extreme.Threshold5m != before.Threshold5m {
		t.Fatalf("crypto toggle changed thresholds or failed: %d", got)
	}
	verify(true)
	loaded, _, err := LoadManaged(p.opt.StatePath, p.opt.Config)
	if err != nil || loaded.StockExtreme == nil || !loaded.StockExtreme.NotifyWechat || loaded.StockExtreme.Threshold5m != 1.5 {
		t.Fatalf("stock settings not restored from managed state: %v", err)
	}
}
