package webpanel

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

func TestInputCompatDurationUnits(t *testing.T) {
	units := map[string][]string{
		"ns": {"纳秒", "ns", "nanosecond", "nanoseconds"},
		"us": {"微秒", "us", "µs", "μs", "microsecond", "microseconds"},
		"ms": {"毫秒", "ms", "millisecond", "milliseconds"},
		"s":  {"秒", "s", "sec", "secs", "second", "seconds"},
		"m":  {"分钟", "分", "m", "min", "mins", "minute", "minutes"},
		"h":  {"小时", "时", "h", "hr", "hrs", "hour", "hours"},
		"d":  {"天", "d", "day", "days"},
	}
	for want, aliases := range units {
		for _, alias := range aliases {
			t.Run(alias, func(t *testing.T) {
				if got := normalizeDurationInput(" １ " + alias + " "); got != "1"+want {
					t.Fatalf("duration = %q, want %q", got, "1"+want)
				}
			})
		}
	}
}

func TestInputCompatDurationPOSTChineseEnglish(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.PollInterval = "３０ SECONDS"
	if w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf); w.Code != 200 {
		t.Fatal(w.Code)
	}
	p.secrets[p.cfg.Endpoints[0].URLEnv] = "https://example.invalid/alerts"
	s := AlertStrategyForm{WebhookID: "default", ID: "rise", Direction: "up", Threshold: 5, ResetRatio: 0.8}
	s.Window, s.Cooldown, s.AnchorTolerance, s.MaxPriceAge = "１小时３０分钟", "７ DAYS", "２分", "１ Minute ３０秒 ２ Milliseconds ３微秒 ４纳秒"
	body := SymbolAlertForm{Market: "binance", Symbol: "BTCUSDT", Strategies: []AlertStrategyForm{s}}
	var data map[string]any
	json.Unmarshal(mustJSON(body), &data)
	data["revision"] = p.revision
	w := request(p, "POST", "/api/symbol-alerts", string(mustJSON(data)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("Chinese/English duration POST rejected: status %d", w.Code)
	}
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Rules[0]
	if cfg.PollInterval != 30*time.Second || got.Window != 90*time.Minute || got.Cooldown != 7*24*time.Hour || got.AnchorTolerance != 2*time.Minute || got.MaxPriceAge != 90*time.Second+2*time.Millisecond+3*time.Microsecond+4*time.Nanosecond {
		t.Fatal("Chinese/English duration persistence changed values or precision")
	}
}

func TestInputCompatDurationPOSTCaseWhitespace(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.PollInterval = "　３０ S "
	if w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf); w.Code != 200 {
		t.Fatal(w.Code)
	}
	p.secrets[p.cfg.Endpoints[0].URLEnv] = "https://example.invalid/alerts"
	s := AlertStrategyForm{WebhookID: "default", ID: "rise", Direction: "up", Threshold: 5, ResetRatio: 0.8}
	s.Window, s.Cooldown, s.AnchorTolerance, s.MaxPriceAge = " １ H ３０ M ", " ０ S ", " ２ M ", " １ M ３０ S "
	body := SymbolAlertForm{Market: "binance", Symbol: "BTCUSDT", Strategies: []AlertStrategyForm{s}}
	var data map[string]any
	json.Unmarshal(mustJSON(body), &data)
	data["revision"] = p.revision
	w := request(p, "POST", "/api/symbol-alerts", string(mustJSON(data)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("case/space duration POST rejected: status %d", w.Code)
	}
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Rules[0]
	if cfg.PollInterval != 30*time.Second || got.Window != 90*time.Minute || got.Cooldown != 0 || got.AnchorTolerance != 2*time.Minute || got.MaxPriceAge != 90*time.Second {
		t.Fatal("duration values changed through persistence")
	}
}

func TestInputCompatStockPOSTPreservesClassPunctuation(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.Markets.Alpaca.Symbols = []string{" brk . b ", "ｂｒｋ－ｂ", "BRK.B", " aapl "}
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("canonical stock POST rejected: status %d", w.Code)
	}
	want := []string{"BRK.B", "BRK-B", "AAPL"}
	if got := p.publicSettings().Markets.Alpaca.Symbols; !reflect.DeepEqual(got, want) {
		t.Fatalf("stock symbols = %q, want %q", got, want)
	}
}

func TestInputCompatCryptoPOSTCanonicalDedup(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.Markets.Binance.Symbols = []string{"btcusdt", "btc / usdt", "BTCUSDT", " ｅｔｈ＿ｕｓｄｔ　", "ETH-USDT", "BTC"}
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("canonical crypto POST rejected: status %d", w.Code)
	}
	want := []string{"BTCUSDT", "ETHUSDT", "BTC"}
	if got := p.publicSettings().Markets.Binance.Symbols; !reflect.DeepEqual(got, want) {
		t.Fatalf("symbols = %q, want %q", got, want)
	}
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil || !reflect.DeepEqual(cfg.Markets.Binance.Symbols, want) {
		t.Fatal("canonical symbols did not survive reload")
	}
}
