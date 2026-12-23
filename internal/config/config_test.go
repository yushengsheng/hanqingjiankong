package config

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/model"
)

const minimalYAML = `markets:
  binance:
    symbols: [BTCUSDT]
endpoints:
  - id: main
    name: Main
    url_env: MARKET_WEBHOOK_URL
    headers_env: MARKET_WEBHOOK_HEADERS
alerts:
  - market: binance
    symbol: BTCUSDT
    strategies:
` + minimalCondition

const minimalCondition = `      - id: btc-short
        webhook_id: main
        window: 1m
        threshold_percent: 5
        direction: both
`

func TestParseAndMarshalRoundTrip(t *testing.T) {
	input := []byte(strings.Replace(minimalYAML, "window: 1m", "window: 7d", 1))
	cfg, err := Parse(input)
	if err != nil {
		t.Fatal(err)
	}
	data, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(cfg, again) {
		t.Fatalf("roundtrip changed cfg\n%+v\n%+v\n%s", cfg, again, data)
	}
}

func TestProviderSymbolLimitsAreRejectedAtConfiguration(t *testing.T) {
	text := strings.Replace(minimalYAML, "BTCUSDT", strings.Repeat("A", 33), 1)
	if _, err := Parse([]byte(text)); err == nil {
		t.Fatal("config accepted symbol rejected by providers")
	}
}

func configFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadConfiguredValues(t *testing.T) {
	content := `dry_run: false
poll_interval: 1m
request_timeout: 1s
history_retention: 32d
database: ./custom.db
binance:
  base_url: http://127.0.0.1:8080
webhook:
  timeout: 3s
  ttl: 1h
  max_attempts: 3
  retry_interval: 1m
  allow_http: true
  retry_unsafe: true
markets:
  alpaca:
    symbols: [BRK.B]
endpoints:
  - id: main
    name: Main
    url_env: TEST_WEBHOOK
    headers_env: TEST_HEADERS
alerts:
  - market: alpaca
    symbol: BRK.B
    strategies:
      - id: stock-week
        webhook_id: main
        window: 7d
        threshold_percent: 2.5
        direction: down
        cooldown: 1d
        reset_ratio: 0.4
        anchor_tolerance: 1h
        max_price_age: 1m
`
	got, err := Load(configFile(t, content))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.DryRun || got.Database != "./custom.db" || got.PollInterval != time.Minute || got.RequestTimeout != time.Second || got.HistoryRetention != 32*24*time.Hour {
		t.Fatalf("configured settings not preserved: %+v", got)
	}
	if got.Binance.BaseURL != "http://127.0.0.1:8080" {
		t.Fatalf("configured providers not preserved: %+v", got)
	}
	if got.Endpoints[0].URLEnv != "TEST_WEBHOOK" || got.Endpoints[0].HeadersEnv != "TEST_HEADERS" || got.Webhook.Timeout != 3*time.Second || got.Webhook.TTL != time.Hour || got.Webhook.MaxAttempts != 3 || got.Webhook.RetryInterval != time.Minute || !got.Webhook.AllowHTTP || !got.Webhook.RetryUnsafe {
		t.Fatalf("configured webhook not preserved: %+v", got.Webhook)
	}
	want := model.Rule{ID: "g-113b722e6d0531215ce848273da573eb43200ede41e7bf4c2ff93636e429016d", WebhookID: "main", Market: "alpaca", Symbol: "BRK.B", Window: 7 * 24 * time.Hour, Threshold: 2.5, Direction: "down", Cooldown: 24 * time.Hour, ResetRatio: 0.4, AnchorTolerance: time.Hour, MaxPriceAge: time.Minute}
	if !reflect.DeepEqual(got.Rules, []model.Rule{want}) {
		t.Fatalf("configured rule = %+v, want %+v", got.Rules, want)
	}
}

func TestLoadRejectsNonStrictYAML(t *testing.T) {
	cases := map[string]string{
		"unknown root":                "poll_intervl: 1m\n" + minimalYAML,
		"unknown binance":             "binance:\n  url: https://example.com\n" + minimalYAML,
		"unknown endpoint":            strings.Replace(minimalYAML, "url_env:", "url:", 1),
		"unknown webhook":             "webhook:\n  url: https://example.com\n" + minimalYAML,
		"unknown rule":                minimalYAML + "        surprise: 123\n",
		"second document":             minimalYAML + "---\ndry_run: false\n",
		"empty second document":       minimalYAML + "---\n",
		"duplicate keys":              "dry_run: true\ndry_run: false\n" + minimalYAML,
		"malformed YAML":              "alerts: [\n",
		"empty file":                  "",
		"null document":               "null\n",
		"null dry run":                "dry_run: null\n" + minimalYAML,
		"null alerts":                 "markets: {}\nalerts: null\n",
		"null nested":                 "webhook: null\n" + minimalYAML,
		"null duration":               "poll_interval: null\n" + minimalYAML,
		"null rule default":           minimalYAML + "        reset_ratio: null\n",
		"numeric duration":            "poll_interval: 30\n" + minimalYAML,
		"nonfinite day duration":      "history_retention: NaNd\n" + minimalYAML,
		"overflow day duration":       "history_retention: 999999999999999999999d\n" + minimalYAML,
		"invalid duration":            "poll_interval: someday\n" + minimalYAML,
		"float day exponent":          "history_retention: 3.2e1d\n" + minimalYAML,
		"quoted bool":                 "dry_run: 'false'\n" + minimalYAML,
		"legacy bool":                 "dry_run: no\n" + minimalYAML,
		"numeric symbol":              strings.Replace(minimalYAML, "symbol: BTCUSDT", "symbol: 123", 1),
		"numeric id":                  strings.Replace(minimalYAML, "id: btc-short", "id: 123", 1),
		"boolean environment name":    strings.Replace(minimalYAML, "MARKET_WEBHOOK_URL", "true", 1),
		"sequence root":               "- rule\n",
		"sequence instead of mapping": "binance: []\n" + minimalYAML,
		"float attempts":              "webhook:\n  max_attempts: 1.9\n" + minimalYAML,
		"yaml alias":                  strings.Replace(strings.Replace(minimalYAML, "MARKET_WEBHOOK_URL", "&auth KEY", 1), "MARKET_WEBHOOK_HEADERS", "*auth", 1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(configFile(t, content)); err == nil {
				t.Fatal("Load accepted invalid YAML")
			}
		})
	}
}

func TestLoadValidatesRules(t *testing.T) {
	replace := func(old, value string) string { return strings.Replace(minimalYAML, old, value, 1) }
	cases := map[string]string{
		"missing markets":             "{}\n",
		"flat rules":                  "rules: []\n",
		"empty id":                    replace("id: btc-short", "id: ''"),
		"unsafe id":                   replace("id: btc-short", "id: ../escape"),
		"spaced id":                   replace("id: btc-short", "id: 'btc short'"),
		"overlong id":                 replace("id: btc-short", "id: "+strings.Repeat("x", 129)),
		"duplicate id":                minimalYAML + minimalCondition,
		"unknown market":              replace("market: binance", "market: kraken"),
		"uppercase market":            replace("market: binance", "market: BINANCE"),
		"empty symbol":                replace("symbol: BTCUSDT", "symbol: ''"),
		"lowercase symbol":            replace("symbol: BTCUSDT", "symbol: btcusdt"),
		"unsafe symbol":               replace("symbol: BTCUSDT", "symbol: BTC/USDT"),
		"symbol query":                replace("symbol: BTCUSDT", "symbol: BTC?key=secret"),
		"symbol whitespace":           replace("symbol: BTCUSDT", "symbol: 'BTC USDT'"),
		"overlong symbol":             replace("symbol: BTCUSDT", "symbol: "+strings.Repeat("A", 65)),
		"missing window":              replace("        window: 1m\n", ""),
		"short window":                replace("window: 1m", "window: 59s"),
		"long window":                 replace("window: 1m", "window: 30d1s"),
		"long valid duration window":  replace("window: 1m", "window: 721h"),
		"zero threshold":              replace("threshold_percent: 5", "threshold_percent: 0"),
		"negative threshold":          replace("threshold_percent: 5", "threshold_percent: -5"),
		"nan threshold":               replace("threshold_percent: 5", "threshold_percent: .nan"),
		"infinite threshold":          replace("threshold_percent: 5", "threshold_percent: .inf"),
		"negative infinite threshold": replace("threshold_percent: 5", "threshold_percent: -.inf"),
		"missing threshold":           replace("        threshold_percent: 5\n", ""),
		"unknown direction":           replace("direction: both", "direction: sideways"),
		"missing direction":           replace("        direction: both\n", ""),
		"zero reset":                  minimalYAML + "        reset_ratio: 0\n",
		"one reset":                   minimalYAML + "        reset_ratio: 1\n",
		"negative reset":              minimalYAML + "        reset_ratio: -0.1\n",
		"nan reset":                   minimalYAML + "        reset_ratio: .nan\n",
		"infinite reset":              minimalYAML + "        reset_ratio: .inf\n",
		"negative cooldown":           minimalYAML + "        cooldown: -1m\n",
		"zero tolerance":              minimalYAML + "        anchor_tolerance: 0s\n",
		"negative tolerance":          minimalYAML + "        anchor_tolerance: -1m\n",
		"zero freshness":              minimalYAML + "        max_price_age: 0s\n",
		"negative freshness":          minimalYAML + "        max_price_age: -1m\n",
		"retention equal coverage":    "history_retention: 3m\n" + minimalYAML,
		"retention below coverage":    "history_retention: 2m\n" + minimalYAML,
		"overflow coverage":           "history_retention: 9223372036854775807ns\n" + minimalYAML + "        anchor_tolerance: 9223372036854775807ns\n",
		"second rule coverage":        "history_retention: 1d\n" + minimalYAML + strings.Replace(strings.Replace(minimalCondition, "btc-short", "btc-long", 1), "window: 1m", "window: 7d", 1),
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(configFile(t, content)); err == nil {
				t.Fatal("Load accepted invalid rules")
			}
		})
	}
}

func TestLoadAcceptsRuleBoundaries(t *testing.T) {
	for _, window := range []string{"1m", "1h", "1d", "7d", "30d"} {
		for _, direction := range []string{"up", "down", "both"} {
			t.Run(window+"/"+direction, func(t *testing.T) {
				content := strings.Replace(strings.Replace(minimalYAML, "window: 1m", "window: "+window, 1), "direction: both", "direction: "+direction, 1) + "        cooldown: 0s\n"
				if _, err := Load(configFile(t, content)); err != nil {
					t.Fatalf("valid rule rejected: %v", err)
				}
			})
		}
	}
}

func TestLoadValidatesRuntimeSettings(t *testing.T) {
	cases := map[string]string{
		"zero poll":                "poll_interval: 0s\n",
		"negative poll":            "poll_interval: -1s\n",
		"subsecond poll":           "poll_interval: 999ms\n",
		"unbounded poll":           "poll_interval: 2h\n",
		"zero request timeout":     "request_timeout: 0s\n",
		"negative request timeout": "request_timeout: -1s\n",
		"long request timeout":     "request_timeout: 61s\n",
		"zero retention":           "history_retention: 0s\n",
		"negative retention":       "history_retention: -1d\n",
		"empty database":           "database: ''\n",
		"blank database":           "database: '  '\n",
		"zero webhook timeout":     "webhook:\n  timeout: 0s\n",
		"long webhook timeout":     "webhook:\n  timeout: 61s\n",
		"negative webhook timeout": "webhook:\n  timeout: -1s\n",
		"zero ttl":                 "webhook:\n  ttl: 0s\n",
		"negative ttl":             "webhook:\n  ttl: -1s\n",
		"zero retry":               "webhook:\n  retry_interval: 0s\n",
		"negative retry":           "webhook:\n  retry_interval: -1s\n",
		"zero attempts":            "webhook:\n  max_attempts: 0\n",
		"negative attempts":        "webhook:\n  max_attempts: -1\n",
		"excessive attempts":       "webhook:\n  max_attempts: 6\n  retry_unsafe: true\n",
		"unacknowledged retry":     "webhook:\n  max_attempts: 2\n",
	}
	for name, prefix := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Load(configFile(t, prefix+minimalYAML)); err == nil {
				t.Fatal("Load accepted invalid runtime settings")
			}
		})
	}
}

func TestLoadAcceptsRuntimeBoundaries(t *testing.T) {
	for _, prefix := range []string{
		"poll_interval: 1s\nrequest_timeout: 1m\n",
		"poll_interval: 1h\nwebhook:\n  timeout: 1m\n  max_attempts: 5\n  retry_unsafe: true\n",
		"history_retention: 180000000001ns\n",
	} {
		if _, err := Load(configFile(t, prefix+minimalYAML)); err != nil {
			t.Fatalf("valid boundary rejected: %v", err)
		}
	}
}

func TestLoadValidatesProviderURLs(t *testing.T) {
	invalid := []string{
		"", "api.binance.com", "/relative", "//example.com/path", "ftp://example.com", "https:///missing-host",
		"http://example.com", "http://192.168.1.1", "http://localhost.example.com", "http://127.0.0.1.example.com", "http://2130706433",
		"https://user:password@example.com", "https://user@example.com", "https://example.com?token=secret", "https://example.com?", "https://example.com#part", "https://example.com#",
		"https://example.com:bad", "https://example.com:0", "https://example.com:65536", "https://example.com:", "https://example.com/%zz", "https://[::1", "https:opaque", "https://[not-an-ip]", "https://::1",
	}
	for _, field := range []struct{ section, name string }{{"binance", "base_url"}, {"binance", "futures_url"}} {
		for _, value := range invalid {
			t.Run(field.section+"."+field.name+"/"+value, func(t *testing.T) {
				content := field.section + ":\n  " + field.name + ": '" + value + "'\n" + minimalYAML
				if _, err := Load(configFile(t, content)); err == nil {
					t.Fatalf("Load accepted unsafe URL %q", value)
				}
			})
		}
	}
}

func TestLoadAcceptsSafeProviderURLs(t *testing.T) {
	for _, value := range []string{"https://example.com", "https://example.com:8443/v2", "http://localhost:1234", "http://127.0.0.1:1234", "http://127.1.2.3:1234", "http://[::1]:1234", "https://[::1]:1234"} {
		t.Run(value, func(t *testing.T) {
			if _, err := Load(configFile(t, "binance:\n  base_url: '"+value+"'\n"+minimalYAML)); err != nil {
				t.Fatalf("safe URL rejected: %v", err)
			}
		})
	}
}

func TestLoadValidatesEnvironmentNames(t *testing.T) {
	for _, field := range []string{"MARKET_WEBHOOK_URL", "MARKET_WEBHOOK_HEADERS"} {
		for _, value := range []string{"", "9KEY", "API-KEY", " API_KEY", "API KEY", "https://example.com", "KEY=value", "密钥"} {
			content := strings.Replace(minimalYAML, field, "'"+value+"'", 1)
			if _, err := Load(configFile(t, content)); err == nil {
				t.Fatal("Load accepted invalid environment variable name")
			}
		}
	}
}

func TestLoadDoesNotResolveSecrets(t *testing.T) {
	t.Setenv("MARKET_WEBHOOK_URL", "http://invalid-live-target.test?secret=not-configs-job")
	t.Setenv("MARKET_WEBHOOK_HEADERS", "not-json")
	got, err := Load(configFile(t, minimalYAML))
	if err != nil {
		t.Fatalf("env values must not affect parsing: %v", err)
	}
	if got.Endpoints[0].URLEnv != "MARKET_WEBHOOK_URL" || got.Endpoints[0].HeadersEnv != "MARKET_WEBHOOK_HEADERS" {
		t.Fatal("Load resolved a secret instead of retaining its environment name")
	}
	if _, err := Load(configFile(t, strings.Replace(minimalYAML, "MARKET_WEBHOOK_URL", "_test_key1", 1))); err != nil {
		t.Fatalf("valid unset environment name rejected: %v", err)
	}
}

func TestLoadMissingFile(t *testing.T) {
	if _, err := Load(filepath.Join(t.TempDir(), "absent.yaml")); err == nil {
		t.Fatal("Load accepted a missing file")
	}
}

func TestLoadURLValidationErrorsDoNotExposeSecrets(t *testing.T) {
	for _, rawURL := range []string{"https://user:VERY_PRIVATE_VALUE@example.com", "https://example.com?token=VERY_PRIVATE_VALUE", "https://example.com:VERY_PRIVATE_VALUE"} {
		_, err := Load(configFile(t, "binance:\n  base_url: '"+rawURL+"'\n"+minimalYAML))
		if err == nil {
			t.Fatal("Load accepted unsafe URL")
		}
		if strings.Contains(err.Error(), "VERY_PRIVATE_VALUE") {
			t.Fatalf("error exposed secret: %v", err)
		}
		if !strings.Contains(err.Error(), "binance.base_url") {
			t.Fatalf("error does not identify the invalid setting: %v", err)
		}
	}
}

func TestLoadDefaults(t *testing.T) {
	got, err := Load(configFile(t, minimalYAML))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got.PollInterval != 30*time.Second || got.RequestTimeout != 10*time.Second || got.HistoryRetention != 32*24*time.Hour {
		t.Fatalf("unexpected timing defaults: %+v", got)
	}
	if !got.DryRun || got.Database != "./data/market-watch.db" {
		t.Fatalf("unexpected safety/storage defaults: %+v", got)
	}
	if got.Binance.BaseURL != "https://api.binance.com" || got.EquitySource != "binance_stocks" {
		t.Fatalf("unexpected provider defaults: %+v", got)
	}
	if got.Endpoints[0].URLEnv != "MARKET_WEBHOOK_URL" || got.Endpoints[0].HeadersEnv != "MARKET_WEBHOOK_HEADERS" || got.Webhook.Timeout != 10*time.Second || got.Webhook.TTL != 5*time.Minute || got.Webhook.MaxAttempts != 1 || got.Webhook.RetryInterval != 30*time.Second || got.Webhook.AllowHTTP || got.Webhook.RetryUnsafe {
		t.Fatalf("unexpected webhook defaults: %+v", got.Webhook)
	}
	wantRules := []model.Rule{{ID: "g-64c76e6ff3f3bc6037319401edce611e712f0f5b93e0cf30da53b4a56aa68339", WebhookID: "main", Market: "binance", Symbol: "BTCUSDT", Window: time.Minute, Threshold: 5, Direction: "both", Cooldown: time.Hour, ResetRatio: 0.8, AnchorTolerance: 2 * time.Minute, MaxPriceAge: 2 * time.Minute}}
	if !reflect.DeepEqual(got.Rules, wantRules) {
		t.Fatalf("rules = %+v, want %+v", got.Rules, wantRules)
	}
}

func TestLegacySnapshotNamesAndRuleKeys(t *testing.T) {
	// These quoted labels were strings in the original v3 snapshots.
	for _, name := range []string{"yes", "false", "0123", "1e2", "2026-12-23", "通知: 默认", "a & b"} {
		input := strings.Replace(minimalYAML, "name: Main", fmt.Sprintf("name: %q", name), 1)
		cfg, err := Parse([]byte(input))
		if err != nil {
			t.Fatal(err)
		}
		doc, err := Marshal(cfg)
		if err != nil {
			t.Fatal(err)
		}
		got, err := Parse(doc)
		if err != nil || len(got.Endpoints) != 1 || got.Endpoints[0].Name != name || len(got.Rules) != 1 {
			t.Fatalf("lost legacy name %q or rule", name)
		}
		want := fmt.Sprintf("g-%x", sha256.Sum256([]byte("binance\x00BTCUSDT\x00btc-short")))
		if got.Rules[0].ID != want {
			t.Fatal("saved rule would lose cooldown identity")
		}
	}
}
