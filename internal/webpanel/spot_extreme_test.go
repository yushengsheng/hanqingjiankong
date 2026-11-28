package webpanel

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"marketwatch/internal/extreme"
)

func TestSpotExtremeSymbolsRouteIsReadOnlyAndAuthenticated(t *testing.T) {
	p := setupSymbolPanel(t)
	const path = "/api/spot-extreme-symbols"
	if w := request(p, "GET", path, "", nil, ""); w.Code != 401 {
		t.Fatalf("public spot catalog returned %d", w.Code)
	}
	cookie, csrf := login(t, p)
	if w := request(p, "GET", path, "", cookie, ""); w.Code != 200 || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("wrong empty private catalog: %d %s", w.Code, w.Body.String())
	}
	calls := 0
	p.opt.SpotSymbols = func(q string, offset, limit int) any {
		calls++
		if q == "ETH/BTC" && offset == 0 && limit == 50 {
			return extreme.SpotDirectoryView{Items: []extreme.SpotDirectoryItem{}}
		}
		if q != "币安人生USDC" || offset != 100000 || limit != 200 {
			t.Fatalf("unexpected query forwarded: %q %d %d", q, offset, limit)
		}
		return extreme.SpotDirectoryView{Total: 100001, CatalogAt: "2026-11-23T01:02:03Z", CatalogGeneration: 3,
			Items: []extreme.SpotDirectoryItem{{Symbol: "币安人生USDC", BaseAsset: "币安人生", QuoteAsset: "USDC", State: "historical", Price: 0.001, QuoteTime: "2026-11-23T01:02:03.123Z"}}}
	}
	for _, query := range []string{"limit=201", "limit=0", "offset=-1", "offset=100001", "offset=", "q=ETHBTC&q=X", "extra=1", "q=%GG", "q=%FF", "q=" + strings.Repeat("x", 129), "q=" + url.QueryEscape(strings.Repeat("币", 43))} {
		if w := request(p, "GET", path+"?"+query, "", cookie, ""); w.Code != 400 {
			t.Fatalf("invalid query returned %d: %q", w.Code, query)
		}
	}
	if w := request(p, "POST", path, "", cookie, csrf); w.Code != 404 || calls != 0 {
		t.Fatalf("write invoked catalog: status=%d calls=%d", w.Code, calls)
	}
	if w := request(p, "GET", path+"?q=ETH%2FBTC", "", cookie, ""); w.Code != 200 || calls != 1 || !strings.Contains(w.Body.String(), `"items":[]`) {
		t.Fatalf("punctuation or pagination defaults were changed: %d %s", w.Code, w.Body.String())
	}
	w := request(p, "GET", path+"?q="+url.QueryEscape("币安人生USDC")+"&offset=100000&limit=200", "", cookie, "")
	var view map[string]json.RawMessage
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || calls != 2 || json.Unmarshal(w.Body.Bytes(), &view) != nil || string(view["total"]) != "100001" || string(view["catalog_generation"]) != "3" {
		t.Fatalf("failed private catalog: %d %s", w.Code, w.Body.String())
	}
	var rows []map[string]any
	if err := json.Unmarshal(view["items"], &rows); err != nil || len(rows) != 1 || rows[0]["symbol"] != "币安人生USDC" || rows[0]["base_asset"] != "币安人生" || rows[0]["quote_asset"] != "USDC" || rows[0]["state"] != "historical" || rows[0]["price"] != 0.001 || rows[0]["quote_time"] != "2026-11-23T01:02:03.123Z" {
		t.Fatalf("unexpected wire contract: %s (%v)", w.Body.String(), err)
	}
}
