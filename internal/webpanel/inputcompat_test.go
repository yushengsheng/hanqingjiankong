package webpanel

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/config"
)

func TestInputCompatSecretsAndIDsRemainByteExact(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.Markets.Binance.Symbols = []string{" btc / usdt "}
	doc.Markets.Binance.Strategies[0].ID = "MiXeD_ID-09"
	doc.AlpacaKey, doc.AlpacaSecret = "  MiXeD Ｋ / _ Key  ", "	Secret Ｓ / _ Case　"
	doc.WebhookURL = "https://example.invalid/MiXeD/Path?Token=aB%2FcD"
	doc.WebhookHeaders = map[string]string{"X-MiXeD": "  VaLuE / Ａ _  "}
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("compatible POST rejected: status %d", w.Code)
	}
	cfg, secrets, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal("managed reload failed")
	}
	if cfg.Markets.Binance.Strategies[0].ID != doc.Markets.Binance.Strategies[0].ID {
		t.Fatal("strategy ID bytes changed")
	}
	if secrets[cfg.Alpaca.KeyEnv] != doc.AlpacaKey || secrets[cfg.Alpaca.SecretEnv] != doc.AlpacaSecret || secrets[cfg.Webhook.URLEnv] != doc.WebhookURL {
		t.Fatal("credential bytes changed")
	}
	var headers map[string]string
	if json.Unmarshal([]byte(secrets[cfg.Webhook.HeadersEnv]), &headers) != nil || !reflect.DeepEqual(headers, doc.WebhookHeaders) {
		t.Fatal("header name or value bytes changed")
	}
	w = request(p, "GET", "/api/settings", "", cookie, "")
	for _, field := range []string{"alpaca_key", "alpaca_secret", "webhook_url", "webhook_headers"} {
		if strings.Contains(w.Body.String(), `"`+field+`"`) {
			t.Fatal("secret field returned by settings API")
		}
	}
}

func TestInputCompatSameValuePersistence(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.Markets.Binance.Strategies[0].Window = "1h0m0.000000001s"
	doc.Markets.Binance.Strategies[0].ID = "Case_Stays"
	doc.Markets.Binance.Strategies[0].Threshold = 5.125
	doc.Markets.Binance.Strategies[0].ResetRatio = 0.8125
	if w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf); w.Code != 200 {
		t.Fatalf("baseline POST rejected: %d", w.Code)
	}
	before, err := os.ReadFile(p.opt.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	initial := p.publicSettings()
	w := request(p, "GET", "/api/settings", "", cookie, "")
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &doc) != nil {
		t.Fatal("GET settings failed")
	}
	if w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf); w.Code != 200 {
		t.Fatalf("unchanged POST rejected: %d", w.Code)
	}
	doc = p.publicSettings()
	doc.PollInterval = "　３０ Seconds "
	doc.Markets.Binance.Symbols = []string{" btc / usdt ", "ＢＴＣ＿ＵＳＤＴ", "BTCUSDT"}
	s := &doc.Markets.Binance.Strategies[0]
	s.Window, s.Cooldown, s.AnchorTolerance, s.MaxPriceAge = "1 HOUR 1 NANOSECOND", "1小时", "2 MINUTES", "120秒"
	if w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf); w.Code != 200 {
		t.Fatalf("equivalent POST rejected: %d", w.Code)
	}
	after, err := os.ReadFile(p.opt.StatePath)
	if err != nil || !bytes.Equal(before, after) || !reflect.DeepEqual(initial, p.publicSettings()) {
		t.Fatal("same-value save changed persisted bytes, revision, or settings")
	}
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil || cfg.Markets.Binance.Strategies[0].Window != time.Hour+time.Nanosecond {
		t.Fatal("same-value persistence lost nanosecond precision")
	}
	if got := cfg.Markets.Binance.Strategies[0]; got.Threshold != 5.125 || got.ResetRatio != 0.8125 || got.ID != "Case_Stays" {
		t.Fatal("persistence changed numeric values or strategy ID")
	}
}

func TestInputCompatInvalidStillRejectedAtomically(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	if w := request(p, "POST", "/api/settings", string(mustJSON(p.publicSettings())), cookie, csrf); w.Code != 200 {
		t.Fatal("baseline save failed")
	}
	before, err := os.ReadFile(p.opt.StatePath)
	if err != nil {
		t.Fatal(err)
	}
	original := p.publicSettings()
	cases := []struct {
		name string
		edit func(*Settings)
	}{
		{"invalid symbol survives dedupe", func(d *Settings) { d.Markets.Binance.Symbols = []string{"btcusdt", "BTC/USDT", "eth@usdt"} }},
		{"stock slash", func(d *Settings) {
			d.Markets.Alpaca.Symbols = []string{"AAPL/MSFT"}
			d.Markets.Alpaca.Strategies = append([]StrategyForm{}, d.Markets.Binance.Strategies...)
		}},
		{"stock underscore", func(d *Settings) {
			d.Markets.Alpaca.Symbols = []string{"BRK_B"}
			d.Markets.Alpaca.Strategies = append([]StrategyForm{}, d.Markets.Binance.Strategies...)
		}},
		{"no unicode compatibility folding", func(d *Settings) { d.Markets.Binance.Symbols = []string{"KUSDT"} }},
		{"zero width is not whitespace", func(d *Settings) { d.Markets.Binance.Symbols = []string{"BTC\u200bUSDT"} }},
		{"empty symbol", func(d *Settings) { d.Markets.Binance.Symbols = []string{" / _ -　"} }},
		{"symbol length", func(d *Settings) { d.Markets.Binance.Symbols = []string{strings.Repeat("a", 33)} }},
		{"invalid ID unchanged", func(d *Settings) { d.Markets.Binance.Strategies[0].ID = " Bad ID " }},
		{"fullwidth ID unchanged", func(d *Settings) { d.Markets.Binance.Strategies[0].ID = "ＩＤ" }},
		{"invalid direction", func(d *Settings) { d.Markets.Binance.Strategies[0].Direction = "UPWARDS" }},
		{"unknown unit", func(d *Settings) { d.Markets.Binance.Strategies[0].Window = "1month" }},
		{"unit suffix garbage", func(d *Settings) { d.Markets.Binance.Strategies[0].Window = "1hourjunk" }},
		{"unit punctuation", func(d *Settings) { d.Markets.Binance.Strategies[0].Window = "1小时!" }},
		{"mixed day hour", func(d *Settings) { d.Markets.Binance.Strategies[0].Window = "1天 2小时" }},
		{"mixed hour day", func(d *Settings) { d.Markets.Binance.Strategies[0].Window = "2小时 1天" }},
		{"negative cooldown", func(d *Settings) { d.Markets.Binance.Strategies[0].Cooldown = "-1秒" }},
		{"zero tolerance", func(d *Settings) { d.Markets.Binance.Strategies[0].AnchorTolerance = "0分钟" }},
		{"overflow duration", func(d *Settings) { d.Markets.Binance.Strategies[0].Window = "999999999999999999999 HOURS" }},
		{"zero poll", func(d *Settings) { d.PollInterval = "0秒" }},
		{"poll range", func(d *Settings) { d.PollInterval = "2小时" }},
		{"threshold range", func(d *Settings) { d.Markets.Binance.Strategies[0].Threshold = -1 }},
		{"reset range", func(d *Settings) { d.Markets.Binance.Strategies[0].ResetRatio = 1 }},
		{"unsafe URL not repaired", func(d *Settings) { d.WebhookURL = " https://example.invalid/MiXeD " }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := p.publicSettings()
			tc.edit(&doc)
			w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
			if w.Code != 400 {
				t.Fatalf("invalid input accepted: status %d", w.Code)
			}
			after, err := os.ReadFile(p.opt.StatePath)
			if err != nil || !bytes.Equal(before, after) || !reflect.DeepEqual(original, p.publicSettings()) {
				t.Fatal("rejected input changed persisted or live settings")
			}
		})
	}
}

func TestInputCompatJSONTypesAndYAMLRemainStrict(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	var doc map[string]any
	if err := json.Unmarshal(mustJSON(p.publicSettings()), &doc); err != nil {
		t.Fatal(err)
	}
	cases := []struct{ name, from, to string }{
		{"threshold string", `"threshold_percent":5`, `"threshold_percent":"5"`},
		{"reset string", `"reset_ratio":0.8`, `"reset_ratio":"0.8"`},
		{"duration number", `"poll_interval":"30s"`, `"poll_interval":30`},
		{"symbol number", `"BTCUSDT"`, `42`},
		{"bool string", `"dry_run":true`, `"dry_run":"true"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := string(mustJSON(doc))
			if !strings.Contains(raw, tc.from) {
				t.Fatal("fixture token missing")
			}
			raw = strings.Replace(raw, tc.from, tc.to, 1)
			if w := request(p, "POST", "/api/settings", raw, cookie, csrf); w.Code != 400 {
				t.Fatalf("wrong JSON type accepted: %d", w.Code)
			}
		})
	}
	for _, raw := range []string{
		"rules:\n - id: KeepCase\n   market: binance\n   symbol: btcusdt\n   window: 1h\n   threshold_percent: 5\n   direction: up\n",
		"rules:\n - id: KeepCase\n   market: binance\n   symbol: BTCUSDT\n   window: 1 H\n   threshold_percent: 5\n   direction: up\n",
	} {
		if _, err := config.Parse([]byte(raw)); err == nil {
			t.Fatal("file configuration parser was relaxed")
		}
	}
}

func TestInputCompatAllDurationFieldsInAlpaca(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.Markets.Alpaca.Symbols = []string{"aapl"}
	doc.Markets.Alpaca.Strategies = append([]StrategyForm{}, doc.Markets.Binance.Strategies...)
	s := &doc.Markets.Alpaca.Strategies[0]
	s.Window, s.Cooldown, s.AnchorTolerance, s.MaxPriceAge = "0.5 DAYS", "+1.5天", "１ MINUTE", "２０００ Milliseconds"
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("Alpaca duration POST rejected: %d", w.Code)
	}
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Markets.Alpaca.Strategies[0]
	if got.Window != 12*time.Hour || got.Cooldown != 36*time.Hour || got.AnchorTolerance != time.Minute || got.MaxPriceAge != 2*time.Second {
		t.Fatal("Alpaca duration or standalone fractional day semantics changed")
	}
}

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
	s := &doc.Markets.Binance.Strategies[0]
	s.Window, s.Cooldown, s.AnchorTolerance, s.MaxPriceAge = "１小时３０分钟", "７ DAYS", "２分", "１ Minute ３０秒 ２ Milliseconds ３微秒 ４纳秒"
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("Chinese/English duration POST rejected: status %d", w.Code)
	}
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Markets.Binance.Strategies[0]
	if cfg.PollInterval != 30*time.Second || got.Window != 90*time.Minute || got.Cooldown != 7*24*time.Hour || got.AnchorTolerance != 2*time.Minute || got.MaxPriceAge != 90*time.Second+2*time.Millisecond+3*time.Microsecond+4*time.Nanosecond {
		t.Fatal("Chinese/English duration persistence changed values or precision")
	}
}

func TestInputCompatDurationPOSTCaseWhitespace(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.PollInterval = "　３０ S "
	s := &doc.Markets.Binance.Strategies[0]
	s.Window, s.Cooldown, s.AnchorTolerance, s.MaxPriceAge = " １ H ３０ M ", " ０ S ", " ２ M ", " １ M ３０ S "
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("case/space duration POST rejected: status %d", w.Code)
	}
	cfg, _, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := cfg.Markets.Binance.Strategies[0]
	if cfg.PollInterval != 30*time.Second || got.Window != 90*time.Minute || got.Cooldown != 0 || got.AnchorTolerance != 2*time.Minute || got.MaxPriceAge != 90*time.Second {
		t.Fatal("duration values changed through persistence")
	}
}

func TestInputCompatStockPOSTPreservesClassPunctuation(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.Markets.Alpaca.Symbols = []string{" brk . b ", "ｂｒｋ－ｂ", "BRK.B", " aapl "}
	doc.Markets.Alpaca.Strategies = append([]StrategyForm{}, doc.Markets.Binance.Strategies...)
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
