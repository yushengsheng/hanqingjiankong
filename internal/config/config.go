// Package config loads the monitor's YAML configuration without resolving secrets.
package config

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"net"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
	"marketwatch/internal/extreme"
	"marketwatch/internal/model"
)

// Config contains validated runtime settings. Credentials are environment names,
// never values; loading a configuration does not read those environment variables.
// Alerts is authoritative when non-nil (including an empty slice); Markets then
// contains observation lists only. Otherwise Markets expands legacy shared
// strategies, and nil Markets preserves the legacy flat-rule schema.
type Config struct {
	PollInterval     time.Duration
	RequestTimeout   time.Duration
	HistoryRetention time.Duration
	Database         string
	DryRun           bool
	Rules            []model.Rule
	Markets          *MarketsConfig
	Alerts           *[]SymbolAlert
	Endpoints        []Endpoint
	Templates        []AlertTemplate
	Extreme          *ExtremeConfig
	StockExtreme     *ExtremeConfig
	EquitySource     string
	Binance          BinanceConfig
	Alpaca           AlpacaConfig
	Webhook          WebhookConfig
}

type BinanceConfig struct {
	BaseURL     string `yaml:"base_url"`
	FuturesURL  string `yaml:"futures_url"`
	StocksWSURL string `yaml:"stocks_ws_url"`
}

type AlpacaConfig struct {
	DataURL    string `yaml:"data_url"`
	TradingURL string `yaml:"trading_url"`
	KeyEnv     string `yaml:"key_env"`
	SecretEnv  string `yaml:"secret_env"`
	Feed       string `yaml:"feed"`
}

type WebhookConfig struct {
	URLEnv        string
	HeadersEnv    string
	Timeout       time.Duration
	TTL           time.Duration
	MaxAttempts   int
	RetryInterval time.Duration
	AllowHTTP     bool
	RetryUnsafe   bool
}

type duration time.Duration

var (
	dayPattern    = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)d$`)
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	symbolPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.-]{0,31}$`)
	envPattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

func (d *duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return fmt.Errorf("duration must be a string with a unit")
	}
	var parsed time.Duration
	var err error
	if strings.HasSuffix(n.Value, "d") {
		if !dayPattern.MatchString(n.Value) {
			return fmt.Errorf("invalid day duration")
		}
		var days float64
		days, err = strconv.ParseFloat(strings.TrimSuffix(n.Value, "d"), 64)
		nanos := days * float64(24*time.Hour)
		if err == nil && (math.IsNaN(nanos) || math.IsInf(nanos, 0) || nanos >= float64(math.MaxInt64) || nanos < float64(math.MinInt64)) {
			err = fmt.Errorf("duration is out of range")
		}
		parsed = time.Duration(nanos)
	} else {
		parsed, err = time.ParseDuration(n.Value)
	}
	if err != nil {
		return fmt.Errorf("invalid duration: %w", err)
	}
	*d = duration(parsed)
	return nil
}

type yamlConfig struct {
	PollInterval     duration            `yaml:"poll_interval"`
	RequestTimeout   duration            `yaml:"request_timeout"`
	HistoryRetention duration            `yaml:"history_retention"`
	Database         string              `yaml:"database"`
	DryRun           bool                `yaml:"dry_run"`
	Rules            []yamlRule          `yaml:"rules,omitempty"`
	Markets          *yamlMarkets        `yaml:"markets,omitempty"`
	Alerts           *[]yamlSymbolAlert  `yaml:"alerts,omitempty"`
	Endpoints        []Endpoint          `yaml:"endpoints,omitempty"`
	Templates        []yamlAlertTemplate `yaml:"templates,omitempty"`
	Extreme          *yamlExtreme        `yaml:"extreme,omitempty"`
	StockExtreme     *yamlExtreme        `yaml:"stock_extreme,omitempty"`
	EquitySource     string              `yaml:"equity_source"`
	Binance          BinanceConfig       `yaml:"binance"`
	Alpaca           AlpacaConfig        `yaml:"alpaca"`
	Webhook          yamlWebhook         `yaml:"webhook"`
}

type ExtremeConfig = extreme.Config

type yamlExtreme struct {
	Enabled      *bool     `yaml:"enabled,omitempty"`
	NotifyWechat *bool     `yaml:"notify_wechat,omitempty"`
	WebhookID    string    `yaml:"webhook_id"`
	Threshold5m  *float64  `yaml:"threshold_5m,omitempty"`
	Threshold1h  *float64  `yaml:"threshold_1h,omitempty"`
	Threshold4h  *float64  `yaml:"threshold_4h,omitempty"`
	Threshold24h *float64  `yaml:"threshold_24h,omitempty"`
	Cooldown     *duration `yaml:"cooldown,omitempty"`
}

func DefaultExtremeConfig() ExtremeConfig { return extreme.DefaultConfig() }

func StockExtremeConfig(c Config) ExtremeConfig {
	if c.StockExtreme != nil {
		return *c.StockExtreme
	}
	e := DefaultExtremeConfig()
	e.NotifyWechat = false
	return e
}

type yamlWebhook struct {
	URLEnv        string   `yaml:"url_env"`
	HeadersEnv    string   `yaml:"headers_env"`
	Timeout       duration `yaml:"timeout"`
	TTL           duration `yaml:"ttl"`
	MaxAttempts   int      `yaml:"max_attempts"`
	RetryInterval duration `yaml:"retry_interval"`
	AllowHTTP     bool     `yaml:"allow_http"`
	RetryUnsafe   bool     `yaml:"retry_unsafe"`
}

type yamlRule struct {
	ID              string    `yaml:"id"`
	Market          string    `yaml:"market"`
	Symbol          string    `yaml:"symbol"`
	Window          duration  `yaml:"window"`
	Threshold       float64   `yaml:"threshold_percent"`
	Direction       string    `yaml:"direction"`
	Cooldown        *duration `yaml:"cooldown"`
	ResetRatio      *float64  `yaml:"reset_ratio"`
	AnchorTolerance *duration `yaml:"anchor_tolerance"`
	MaxPriceAge     *duration `yaml:"max_price_age"`
}

func defaults() yamlConfig {
	return yamlConfig{
		PollInterval: duration(30 * time.Second), RequestTimeout: duration(10 * time.Second),
		HistoryRetention: duration(32 * 24 * time.Hour), Database: "./data/market-watch.db", DryRun: true,
		EquitySource: "alpaca",
		Binance:      BinanceConfig{BaseURL: "https://api.binance.com", FuturesURL: "https://fapi.binance.com", StocksWSURL: "wss://nbstream.binance.com/equity"},
		Alpaca:       AlpacaConfig{DataURL: "https://data.alpaca.markets", TradingURL: "https://paper-api.alpaca.markets", KeyEnv: "ALPACA_API_KEY", SecretEnv: "ALPACA_API_SECRET", Feed: "iex"},
		Webhook:      yamlWebhook{URLEnv: "MARKET_WEBHOOK_URL", HeadersEnv: "MARKET_WEBHOOK_HEADERS", Timeout: duration(10 * time.Second), TTL: duration(5 * time.Minute), MaxAttempts: 1, RetryInterval: duration(30 * time.Second)},
	}
}

// checkYAMLTypes prevents yaml.v3's permissive scalar conversions (e.g. a
// float becoming an integer or "no" becoming false). Aliases/merges are rejected
// so no second path can bypass the same explicit, inspectable schema.
func checkYAMLTypes(n *yaml.Node, typ reflect.Type) error {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	invalid := func() error { return fmt.Errorf("invalid YAML type at line %d", n.Line) }
	if n.Kind == yaml.AliasNode || n.Tag == "!!null" {
		return invalid()
	}
	if typ == reflect.TypeFor[duration]() {
		if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
			return invalid()
		}
		return nil
	}
	switch typ.Kind() {
	case reflect.Struct:
		if n.Kind != yaml.MappingNode {
			return invalid()
		}
		fields := make(map[string]reflect.Type, typ.NumField())
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			fields[strings.Split(f.Tag.Get("yaml"), ",")[0]] = f.Type
		}
		seen := make(map[string]bool, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			key, value := n.Content[i], n.Content[i+1]
			if key.Tag != "!!str" || key.Kind != yaml.ScalarNode || seen[key.Value] {
				return invalid()
			}
			seen[key.Value] = true
			fieldType, exists := fields[key.Value]
			if !exists {
				return fmt.Errorf("unknown config key at line %d", key.Line)
			}
			if err := checkYAMLTypes(value, fieldType); err != nil {
				return err
			}
		}
	case reflect.Slice:
		if n.Kind != yaml.SequenceNode {
			return invalid()
		}
		for _, child := range n.Content {
			if err := checkYAMLTypes(child, typ.Elem()); err != nil {
				return err
			}
		}
	case reflect.String:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
			return invalid()
		}
	case reflect.Bool:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!bool" {
			return invalid()
		}
	case reflect.Int:
		if n.Kind != yaml.ScalarNode || n.Tag != "!!int" {
			return invalid()
		}
	case reflect.Float64:
		if n.Kind != yaml.ScalarNode || (n.Tag != "!!float" && n.Tag != "!!int") {
			return invalid()
		}
	}
	return nil
}

// Load reads a YAML file and returns settings with defaults applied.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	return Parse(data)
}

// Parse validates a complete YAML document without filesystem effects.
func Parse(data []byte) (Config, error) {
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	var document yaml.Node
	if err := decoder.Decode(&document); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if len(document.Content) != 1 || document.Content[0].Kind != yaml.MappingNode {
		return Config{}, fmt.Errorf("config must be a YAML mapping")
	}
	if err := checkYAMLTypes(document.Content[0], reflect.TypeFor[yamlConfig]()); err != nil {
		return Config{}, err
	}
	keys := make(map[string]bool)
	for i := 0; i < len(document.Content[0].Content); i += 2 {
		keys[document.Content[0].Content[i].Value] = true
	}
	if keys["rules"] && keys["markets"] {
		return Config{}, fmt.Errorf("config must not contain both rules and markets")
	}
	if keys["alerts"] && (!keys["markets"] || keys["rules"]) {
		return Config{}, fmt.Errorf("alerts require markets and must not coexist with legacy rules")
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return Config{}, fmt.Errorf("config must contain exactly one YAML document")
	}
	raw := defaults()
	strict := yaml.NewDecoder(bytes.NewReader(data))
	strict.KnownFields(true)
	if err := strict.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if err := validateStocksWSURL(raw.Binance.StocksWSURL); err != nil {
		return Config{}, err
	}
	cfg := Config{
		PollInterval: time.Duration(raw.PollInterval), RequestTimeout: time.Duration(raw.RequestTimeout), HistoryRetention: time.Duration(raw.HistoryRetention),
		Database: raw.Database, DryRun: raw.DryRun, EquitySource: raw.EquitySource, Binance: raw.Binance, Alpaca: raw.Alpaca,
		Webhook: WebhookConfig{URLEnv: raw.Webhook.URLEnv, HeadersEnv: raw.Webhook.HeadersEnv, Timeout: time.Duration(raw.Webhook.Timeout), TTL: time.Duration(raw.Webhook.TTL), MaxAttempts: raw.Webhook.MaxAttempts, RetryInterval: time.Duration(raw.Webhook.RetryInterval), AllowHTTP: raw.Webhook.AllowHTTP, RetryUnsafe: raw.Webhook.RetryUnsafe},
	}
	for _, r := range raw.Rules {
		cfg.Rules = append(cfg.Rules, r.rule())
	}
	cfg.Endpoints = raw.Endpoints
	cfg.Templates = templatesFromYAML(raw.Templates)
	decodeExtreme := func(r *yamlExtreme, ext ExtremeConfig) ExtremeConfig {
		if r == nil {
			return ext
		}
		if r.Enabled != nil {
			ext.Enabled = *r.Enabled
		}
		if r.NotifyWechat != nil {
			ext.NotifyWechat = *r.NotifyWechat
		}
		ext.WebhookID = r.WebhookID
		if r.Threshold5m != nil {
			ext.Threshold5m = *r.Threshold5m
		}
		if r.Threshold1h != nil {
			ext.Threshold1h = *r.Threshold1h
		}
		if r.Threshold4h != nil {
			ext.Threshold4h = *r.Threshold4h
		}
		if r.Threshold24h != nil {
			ext.Threshold24h = *r.Threshold24h
		}
		if r.Cooldown != nil {
			ext.Cooldown = time.Duration(*r.Cooldown)
		}
		return ext
	}
	ext := decodeExtreme(raw.Extreme, DefaultExtremeConfig())
	if err := ext.Validate(); err != nil {
		return Config{}, err
	}
	cfg.Extreme = &ext
	if raw.StockExtreme != nil {
		stock := decodeExtreme(raw.StockExtreme, StockExtremeConfig(cfg))
		if err := stock.Validate(); err != nil {
			return Config{}, err
		}
		if stock.WebhookID != "" {
			return Config{}, fmt.Errorf("stock_extreme does not support Webhook")
		}
		cfg.StockExtreme = &stock
	}
	if raw.Alerts != nil {
		alerts := alertsFromYAML(*raw.Alerts)
		cfg.Alerts = &alerts
	}
	if raw.Markets != nil {
		markets := MarketsConfig{Binance: raw.Markets.Binance.group(), Alpaca: raw.Markets.Alpaca.group()}
		return WithMarkets(cfg, markets)
	}
	if err := cfg.validateRuntime(); err != nil {
		return Config{}, err
	}
	if err := cfg.validateRules(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func (d duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// Marshal emits the same strict schema used by Load; no secret values are included.
func Marshal(c Config) ([]byte, error) {
	c = WithProviderDefaults(c)
	if c.Alerts != nil && c.Markets == nil {
		return nil, fmt.Errorf("alerts require markets observation lists")
	}
	if c.Markets != nil {
		var err error
		c, err = WithMarkets(c, *c.Markets)
		if err != nil {
			return nil, err
		}
	}
	if err := c.validateRuntime(); err != nil {
		return nil, err
	}
	if err := c.validateRules(); err != nil {
		return nil, err
	}
	raw := yamlConfig{PollInterval: duration(c.PollInterval), RequestTimeout: duration(c.RequestTimeout), HistoryRetention: duration(c.HistoryRetention), Database: c.Database, DryRun: c.DryRun, Binance: c.Binance, Alpaca: c.Alpaca, Webhook: yamlWebhook{URLEnv: c.Webhook.URLEnv, HeadersEnv: c.Webhook.HeadersEnv, Timeout: duration(c.Webhook.Timeout), TTL: duration(c.Webhook.TTL), MaxAttempts: c.Webhook.MaxAttempts, RetryInterval: duration(c.Webhook.RetryInterval), AllowHTTP: c.Webhook.AllowHTTP, RetryUnsafe: c.Webhook.RetryUnsafe}}
	raw.Endpoints = c.Endpoints
	raw.Templates = templatesYAML(c.Templates)
	raw.EquitySource = c.EquitySource
	if c.Extreme != nil {
		e := *c.Extreme
		cd := duration(e.Cooldown)
		raw.Extreme = &yamlExtreme{Enabled: &e.Enabled, NotifyWechat: &e.NotifyWechat, WebhookID: e.WebhookID, Threshold5m: &e.Threshold5m, Threshold1h: &e.Threshold1h, Threshold4h: &e.Threshold4h, Threshold24h: &e.Threshold24h, Cooldown: &cd}
	}
	if c.StockExtreme != nil {
		e := *c.StockExtreme
		cd := duration(e.Cooldown)
		raw.StockExtreme = &yamlExtreme{Enabled: &e.Enabled, NotifyWechat: &e.NotifyWechat, Threshold5m: &e.Threshold5m, Threshold1h: &e.Threshold1h, Threshold4h: &e.Threshold4h, Threshold24h: &e.Threshold24h, Cooldown: &cd}
	}
	if c.Markets != nil {
		raw.Markets = &yamlMarkets{Binance: groupYAML(c.Markets.Binance), Alpaca: groupYAML(c.Markets.Alpaca)}
		if c.Alerts != nil {
			alerts := alertsYAML(*c.Alerts)
			raw.Alerts = &alerts
		}
		return yaml.Marshal(raw)
	}
	for _, r := range c.Rules {
		cd, at, ma := duration(r.Cooldown), duration(r.AnchorTolerance), duration(r.MaxPriceAge)
		rr := r.ResetRatio
		raw.Rules = append(raw.Rules, yamlRule{ID: r.ID, Market: r.Market, Symbol: r.Symbol, Window: duration(r.Window), Threshold: r.Threshold, Direction: r.Direction, Cooldown: &cd, ResetRatio: &rr, AnchorTolerance: &at, MaxPriceAge: &ma})
	}
	return yaml.Marshal(raw)
}

func validateURL(name, value string) error {
	// Never return the raw value or url.Parse error: either can contain secrets.
	invalid := func() error {
		return fmt.Errorf("%s must be an absolute HTTPS URL (or loopback HTTP for tests) without userinfo, query or fragment", name)
	}
	u, err := url.Parse(value)
	if err != nil || u.Hostname() == "" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(value, "#") {
		return invalid()
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		loopback := strings.EqualFold(u.Hostname(), "localhost") || (ip != nil && ip.IsLoopback())
		if u.Scheme != "http" || !loopback {
			return invalid()
		}
	}
	if strings.HasSuffix(u.Host, ":") {
		return invalid()
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return invalid()
		}
	}
	return nil
}

// WithProviderDefaults supports callers compiled against the older Config shape.
// Parse still rejects an explicitly empty URL in a YAML document.
func WithProviderDefaults(c Config) Config {
	if c.Binance.StocksWSURL == "" {
		c.Binance.StocksWSURL = "wss://nbstream.binance.com/equity"
	}
	return c
}

func validateStocksWSURL(value string) error {
	// Reuse the same strict host/port/path policy without exposing raw URLs.
	u, err := url.Parse(value)
	if err == nil && !strings.Contains(value, "#") && (u.Scheme == "wss" || u.Scheme == "ws") {
		if u.Scheme == "wss" {
			u.Scheme = "https"
		} else {
			u.Scheme = "http"
		}
		if validateURL("binance.stocks_ws_url", u.String()) == nil {
			return nil
		}
	}
	return fmt.Errorf("binance.stocks_ws_url must be an absolute WSS URL (or loopback WS for tests) without userinfo, query or fragment")
}

func (c Config) validateRuntime() error {
	if c.StockExtreme != nil {
		if err := c.StockExtreme.Validate(); err != nil {
			return err
		}
		if c.StockExtreme.WebhookID != "" {
			return fmt.Errorf("stock_extreme does not support Webhook")
		}
	}
	if c.Extreme != nil {
		if err := c.Extreme.Validate(); err != nil {
			return err
		}
	}
	if c.EquitySource != "alpaca" && c.EquitySource != "binance_futures" && c.EquitySource != "binance_stocks" {
		return fmt.Errorf("equity_source must be alpaca, binance_futures or binance_stocks")
	}
	if err := validateStocksWSURL(c.Binance.StocksWSURL); err != nil {
		return err
	}
	if c.Alpaca.Feed != "iex" && c.Alpaca.Feed != "sip" {
		return fmt.Errorf("alpaca.feed must be iex or sip")
	}
	for _, env := range []struct{ name, value string }{
		{"alpaca.key_env", c.Alpaca.KeyEnv},
		{"alpaca.secret_env", c.Alpaca.SecretEnv},
		{"webhook.url_env", c.Webhook.URLEnv},
		{"webhook.headers_env", c.Webhook.HeadersEnv},
	} {
		if !envPattern.MatchString(env.value) {
			return fmt.Errorf("%s must be a valid environment variable name, not a credential value", env.name)
		}
	}
	for _, endpoint := range []struct{ name, value string }{
		{"binance.base_url", c.Binance.BaseURL},
		{"binance.futures_url", c.Binance.FuturesURL},
		{"alpaca.data_url", c.Alpaca.DataURL},
		{"alpaca.trading_url", c.Alpaca.TradingURL},
	} {
		if err := validateURL(endpoint.name, endpoint.value); err != nil {
			return err
		}
	}
	if c.PollInterval < time.Second || c.PollInterval > time.Hour {
		return fmt.Errorf("poll_interval must be between 1s and 1h")
	}
	if c.RequestTimeout <= 0 || c.RequestTimeout > time.Minute {
		return fmt.Errorf("request_timeout must be positive and at most 1m")
	}
	if c.HistoryRetention <= 0 {
		return fmt.Errorf("history_retention must be positive")
	}
	if strings.TrimSpace(c.Database) == "" {
		return fmt.Errorf("database must not be empty")
	}
	if c.Webhook.Timeout <= 0 || c.Webhook.Timeout > time.Minute {
		return fmt.Errorf("webhook.timeout must be positive and at most 1m")
	}
	if c.Webhook.TTL <= 0 {
		return fmt.Errorf("webhook.ttl must be positive")
	}
	if c.Webhook.RetryInterval <= 0 {
		return fmt.Errorf("webhook.retry_interval must be positive")
	}
	if c.Webhook.MaxAttempts < 1 || c.Webhook.MaxAttempts > 5 {
		return fmt.Errorf("webhook.max_attempts must be between 1 and 5")
	}
	if c.Webhook.MaxAttempts > 1 && !c.Webhook.RetryUnsafe {
		return fmt.Errorf("webhook.retry_unsafe must be true when max_attempts exceeds 1; retries can duplicate notifications")
	}
	return validateEndpoints(c, c.Endpoints)
}

func (c Config) validateRules() error {
	if len(c.Rules) == 0 && c.Markets == nil {
		return fmt.Errorf("rules must contain at least one rule")
	}
	ids := make(map[string]struct{}, len(c.Rules))
	targets := make(map[string]bool, len(c.Endpoints))
	for _, e := range c.Endpoints {
		targets[e.ID] = true
	}
	for i, r := range c.Rules {
		prefix := fmt.Sprintf("rules[%d]", i)
		if c.Alerts != nil && !targets[r.WebhookID] {
			return fmt.Errorf("%s.webhook_id must reference an endpoint", prefix)
		}
		if !idPattern.MatchString(r.ID) {
			return fmt.Errorf("%s.id must be 1..128 ASCII letters, digits, underscores or hyphens, starting with a letter or digit", prefix)
		}
		if _, exists := ids[r.ID]; exists {
			return fmt.Errorf("%s.id must be unique", prefix)
		}
		ids[r.ID] = struct{}{}
		if r.Market != "binance" && r.Market != "alpaca" {
			return fmt.Errorf("%s.market must be binance or alpaca", prefix)
		}
		if !symbolPattern.MatchString(r.Symbol) {
			return fmt.Errorf("%s.symbol must be an uppercase ASCII symbol of 1..32 characters", prefix)
		}
		if r.Window < time.Minute || r.Window > 30*24*time.Hour {
			return fmt.Errorf("%s.window must be between 1m and 30d", prefix)
		}
		if r.Threshold <= 0 || math.IsNaN(r.Threshold) || math.IsInf(r.Threshold, 0) {
			return fmt.Errorf("%s.threshold_percent must be finite and positive", prefix)
		}
		if r.Direction != "up" && r.Direction != "down" && r.Direction != "both" {
			return fmt.Errorf("%s.direction must be up, down or both", prefix)
		}
		if r.ResetRatio <= 0 || r.ResetRatio >= 1 || math.IsNaN(r.ResetRatio) {
			return fmt.Errorf("%s.reset_ratio must be strictly between 0 and 1", prefix)
		}
		if r.Cooldown < 0 {
			return fmt.Errorf("%s.cooldown must not be negative", prefix)
		}
		if r.AnchorTolerance <= 0 {
			return fmt.Errorf("%s.anchor_tolerance must be positive", prefix)
		}
		if r.MaxPriceAge <= 0 {
			return fmt.Errorf("%s.max_price_age must be positive", prefix)
		}
		// Subtract before comparing so an untrusted tolerance cannot overflow.
		if c.HistoryRetention <= r.Window || c.HistoryRetention-r.Window <= r.AnchorTolerance {
			return fmt.Errorf("history_retention must exceed %s.window + anchor_tolerance", prefix)
		}
	}
	return nil
}
