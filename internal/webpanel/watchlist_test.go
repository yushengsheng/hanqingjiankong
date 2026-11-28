package webpanel

import (
	"encoding/json"
	"errors"
	"marketwatch/internal/config"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestWatchlistAtomicMergePreservesSettingsAndSecrets(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.WebhookURL = "https://example.invalid/PRIVATE"
	doc.AlpacaKey = "key"
	doc.AlpacaSecret = "secret"
	if w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf); w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	before := p.publicSettings()
	secrets := cloneSecrets(p.secrets)
	body := `{"revision":"` + p.revision + `","market":"alpaca","symbols":[" ｑｑｑ ","AAPL"]}`
	w := request(p, "POST", "/api/watchlist", body, cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("independent watchlist save %d %s", w.Code, w.Body.String())
	}
	var after Settings
	w = request(p, "GET", "/api/settings", "", cookie, "")
	if err := json.Unmarshal(w.Body.Bytes(), &after); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after.Markets.Binance, before.Markets.Binance) || !reflect.DeepEqual(after.Markets.Alpaca.Strategies, before.Markets.Alpaca.Strategies) || after.PollInterval != before.PollInterval || after.DryRun != before.DryRun || !reflect.DeepEqual(p.secrets, secrets) || !reflect.DeepEqual(after.Markets.Alpaca.Symbols, []string{"QQQ", "AAPL"}) {
		t.Fatalf("watchlist changed unrelated settings: %+v", after)
	}
	cfg, restored, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil || !reflect.DeepEqual(restored, secrets) || !reflect.DeepEqual(cfg.Markets.Alpaca.Symbols, []string{"QQQ", "AAPL"}) {
		t.Fatalf("persisted merge mismatch: %v", err)
	}
	if strings.Contains(w.Body.String(), "PRIVATE") || strings.Contains(w.Body.String(), "secret") {
		t.Fatal("secrets leaked")
	}
}

func TestWatchlistValidationConflictAndSecurity(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	rev := p.revision
	good := `{"revision":"` + rev + `","market":"binance","symbols":["BTCUSDT"]}`
	if w := request(p, "POST", "/api/watchlist", good, nil, ""); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := request(p, "POST", "/api/watchlist", good, cookie, ""); w.Code != 403 {
		t.Fatal(w.Code)
	}
	r := httptest.NewRequest("POST", "https://127.0.0.1:18443/api/watchlist", strings.NewReader(good))
	r.AddCookie(cookie)
	r.Header.Set("X-CSRF-Token", csrf)
	r.Header.Set("Origin", "https://evil.invalid")
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, body := range []string{`{"revision":"old","market":"binance","symbols":[]}`, `{"revision":"` + rev + `","market":"other","symbols":[]}`, `{"revision":"` + rev + `","market":"binance","symbols":null}`, `{"revision":"` + rev + `","market":"binance"}`, `{"revision":"` + rev + `","market":"binance","symbols":["💥"]}`, `{"revision":"` + rev + `","market":"binance","symbols":[],"dry_run":false}`} {
		want := 400
		if strings.Contains(body, `"old"`) {
			want = 409
		}
		w := request(p, "POST", "/api/watchlist", body, cookie, csrf)
		if w.Code != want {
			t.Fatalf("want %d got %d %s", want, w.Code, w.Body.String())
		}
		if p.revision != rev {
			t.Fatal("invalid request changed config")
		}
	}
	p.opt.Apply = func(config.Config, map[string]string, func() error) error { return errors.New("failed") }
	if w := request(p, "POST", "/api/watchlist", good, cookie, csrf); w.Code != 400 || p.revision != rev {
		t.Fatal("failed apply changed config")
	}
}

func TestSettingsObservationOnlyNeedsNoWebhookOrAlpacaAndRejectsPartialDraft(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.DryRun = false
	doc.Markets.Binance.Strategies = []StrategyForm{}
	doc.Markets.Alpaca = MarketForm{Symbols: []string{"QQQ"}, Strategies: []StrategyForm{}}
	if w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf); w.Code != 200 {
		t.Fatalf("observation only rejected: %d %s", w.Code, w.Body.String())
	}
	doc = p.publicSettings()
	doc.AlpacaKey = "partial-key"
	if w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf); w.Code != 400 {
		t.Fatalf("unpaired credential draft accepted: %d", w.Code)
	}
}
