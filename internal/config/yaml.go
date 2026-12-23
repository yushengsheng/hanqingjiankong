package config

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/pb33f/go-yaml"
)

type duration time.Duration

var dayPattern = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)d$`)

// ParseDuration accepts standard Go durations and a single decimal day value.
// Input aliases specific to the web UI are normalized at the HTTP boundary.
func ParseDuration(value string) (time.Duration, error) {
	if !strings.HasSuffix(value, "d") {
		return time.ParseDuration(value)
	}
	if !dayPattern.MatchString(value) {
		return 0, fmt.Errorf("invalid day duration")
	}
	days, err := strconv.ParseFloat(strings.TrimSuffix(value, "d"), 64)
	if err != nil {
		return 0, err
	}
	nanos := days * float64(24*time.Hour)
	if math.IsNaN(nanos) || math.IsInf(nanos, 0) || nanos >= float64(math.MaxInt64) || nanos < float64(math.MinInt64) {
		return 0, fmt.Errorf("duration is out of range")
	}
	return time.Duration(nanos), nil
}

func (d *duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.Tag != "!!str" {
		return fmt.Errorf("duration must be a string with a unit")
	}
	parsed, err := ParseDuration(n.Value)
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
	Markets          *MarketsConfig      `yaml:"markets"`
	Alerts           []yamlSymbolAlert   `yaml:"alerts"`
	Endpoints        []Endpoint          `yaml:"endpoints"`
	DefaultWebhookID string              `yaml:"default_webhook_id,omitempty"`
	Templates        []yamlAlertTemplate `yaml:"templates,omitempty"`
	EquitySource     string              `yaml:"equity_source"`
	Binance          BinanceConfig       `yaml:"binance"`
	Webhook          yamlWebhook         `yaml:"webhook"`
}

type yamlWebhook struct {
	Timeout       duration `yaml:"timeout"`
	TTL           duration `yaml:"ttl"`
	MaxAttempts   int      `yaml:"max_attempts"`
	RetryInterval duration `yaml:"retry_interval"`
	AllowHTTP     bool     `yaml:"allow_http"`
	RetryUnsafe   bool     `yaml:"retry_unsafe"`
}

func defaults() yamlConfig {
	return yamlConfig{
		PollInterval: duration(30 * time.Second), RequestTimeout: duration(10 * time.Second),
		HistoryRetention: duration(32 * 24 * time.Hour), Database: "./data/market-watch.db", DryRun: true,
		EquitySource: "binance_stocks",
		Binance:      BinanceConfig{BaseURL: "https://api.binance.com", FuturesURL: "https://fapi.binance.com", StocksWSURL: defaultStocksWSURL},
		Webhook:      yamlWebhook{Timeout: duration(10 * time.Second), TTL: duration(5 * time.Minute), MaxAttempts: 1, RetryInterval: duration(30 * time.Second)},
	}
}

// Only types reachable from yamlConfig are cached. Document values and the
// duplicate-key check remain local to each mapping.
var yamlFields sync.Map

func fieldsFor(typ reflect.Type) map[string]reflect.Type {
	if fields, ok := yamlFields.Load(typ); ok {
		return fields.(map[string]reflect.Type)
	}
	fields := make(map[string]reflect.Type, typ.NumField())
	for i := range typ.NumField() {
		field := typ.Field(i)
		name, _, _ := strings.Cut(field.Tag.Get("yaml"), ",")
		fields[name] = field.Type
	}
	yamlFields.Store(typ, fields)
	return fields
}

// checkYAMLTypes prevents permissive scalar conversions (e.g. a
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
		fields := fieldsFor(typ)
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
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return Config{}, fmt.Errorf("config must contain exactly one YAML document")
	}
	raw := defaults()
	// Field names, duplicate keys, scalar types and aliases were checked above.
	// Decode that same tree so large rule sets are not parsed twice.
	if err := document.Decode(&raw); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if raw.Markets == nil {
		return Config{}, fmt.Errorf("markets is required")
	}
	if raw.Binance.StocksWSURL == "" {
		return Config{}, fmt.Errorf("binance.stocks_ws_url is required")
	}
	alerts := alertsFromYAML(raw.Alerts)
	cfg := Config{
		PollInterval: time.Duration(raw.PollInterval), RequestTimeout: time.Duration(raw.RequestTimeout),
		HistoryRetention: time.Duration(raw.HistoryRetention), Database: raw.Database, DryRun: raw.DryRun,
		EquitySource: raw.EquitySource, Binance: raw.Binance, Alerts: alerts,
		Endpoints: raw.Endpoints, DefaultWebhookID: raw.DefaultWebhookID, Templates: templatesFromYAML(raw.Templates),
		Webhook: WebhookConfig{
			Timeout: time.Duration(raw.Webhook.Timeout), TTL: time.Duration(raw.Webhook.TTL),
			MaxAttempts: raw.Webhook.MaxAttempts, RetryInterval: time.Duration(raw.Webhook.RetryInterval),
			AllowHTTP: raw.Webhook.AllowHTTP, RetryUnsafe: raw.Webhook.RetryUnsafe,
		},
	}
	return WithMarkets(cfg, *raw.Markets)
}

func (d duration) MarshalYAML() (any, error) { return time.Duration(d).String(), nil }

// Marshal emits the same strict schema used by Load; no secret values are included.
func Marshal(c Config) ([]byte, error) {
	_, data, err := PrepareSnapshot(c)
	return data, err
}

// PrepareSnapshot returns the validated configuration and its canonical file
// representation together. Compiled rules never come from the caller's cache.
func PrepareSnapshot(c Config) (Config, []byte, error) {
	if c.Markets == nil {
		return Config{}, nil, fmt.Errorf("markets is required")
	}
	c, err := WithMarkets(c, *c.Markets)
	if err != nil {
		return Config{}, nil, err
	}
	data, err := yaml.Marshal(yamlConfig{
		PollInterval: duration(c.PollInterval), RequestTimeout: duration(c.RequestTimeout),
		HistoryRetention: duration(c.HistoryRetention), Database: c.Database, DryRun: c.DryRun,
		Markets: c.Markets, Alerts: alertsYAML(c.Alerts), Endpoints: c.Endpoints,
		DefaultWebhookID: c.DefaultWebhookID, Templates: templatesYAML(c.Templates),
		EquitySource: c.EquitySource, Binance: c.Binance,
		Webhook: yamlWebhook{
			Timeout: duration(c.Webhook.Timeout), TTL: duration(c.Webhook.TTL),
			MaxAttempts: c.Webhook.MaxAttempts, RetryInterval: duration(c.Webhook.RetryInterval),
			AllowHTTP: c.Webhook.AllowHTTP, RetryUnsafe: c.Webhook.RetryUnsafe,
		},
	})
	return c, data, err
}

type yamlAlertTemplate struct {
	ID         string              `yaml:"id"`
	Name       string              `yaml:"name"`
	Strategies []yamlAlertStrategy `yaml:"strategies"`
}

type yamlSymbolAlert struct {
	Market     string              `yaml:"market"`
	Symbol     string              `yaml:"symbol"`
	Strategies []yamlAlertStrategy `yaml:"strategies"`
}

type yamlAlertStrategy struct {
	ID              string    `yaml:"id"`
	Window          duration  `yaml:"window"`
	Threshold       float64   `yaml:"threshold_percent"`
	Direction       string    `yaml:"direction"`
	Cooldown        *duration `yaml:"cooldown"`
	ResetRatio      *float64  `yaml:"reset_ratio"`
	AnchorTolerance *duration `yaml:"anchor_tolerance"`
	MaxPriceAge     *duration `yaml:"max_price_age"`
	WebhookID       string    `yaml:"webhook_id"`
	Paused          bool      `yaml:"paused,omitempty"`
}

func strategiesFromYAML(raw []yamlAlertStrategy) []AlertStrategy {
	out := make([]AlertStrategy, len(raw))
	for i, s := range raw {
		condition := Strategy{
			ID: s.ID, Window: time.Duration(s.Window), Threshold: s.Threshold, Direction: s.Direction,
			Cooldown: time.Hour, ResetRatio: 0.8, AnchorTolerance: 2 * time.Minute, MaxPriceAge: 2 * time.Minute,
		}
		if s.Cooldown != nil {
			condition.Cooldown = time.Duration(*s.Cooldown)
		}
		if s.ResetRatio != nil {
			condition.ResetRatio = *s.ResetRatio
		}
		if s.AnchorTolerance != nil {
			condition.AnchorTolerance = time.Duration(*s.AnchorTolerance)
		}
		if s.MaxPriceAge != nil {
			condition.MaxPriceAge = time.Duration(*s.MaxPriceAge)
		}
		out[i] = AlertStrategy{Strategy: condition, WebhookID: s.WebhookID, Paused: s.Paused}
	}
	return out
}

func strategiesYAML(strategies []AlertStrategy) []yamlAlertStrategy {
	raw := make([]yamlAlertStrategy, len(strategies))
	for i, s := range strategies {
		cd, rr, at, ma := duration(s.Cooldown), s.ResetRatio, duration(s.AnchorTolerance), duration(s.MaxPriceAge)
		raw[i] = yamlAlertStrategy{
			ID: s.ID, Window: duration(s.Window), Threshold: s.Threshold, Direction: s.Direction,
			Cooldown: &cd, ResetRatio: &rr, AnchorTolerance: &at, MaxPriceAge: &ma,
			WebhookID: s.WebhookID, Paused: s.Paused,
		}
	}
	return raw
}

func alertsFromYAML(raw []yamlSymbolAlert) []SymbolAlert {
	alerts := make([]SymbolAlert, len(raw))
	for i, a := range raw {
		alerts[i] = SymbolAlert{Market: a.Market, Symbol: a.Symbol, Strategies: strategiesFromYAML(a.Strategies)}
	}
	return alerts
}

func alertsYAML(alerts []SymbolAlert) []yamlSymbolAlert {
	raw := make([]yamlSymbolAlert, len(alerts))
	for i, a := range alerts {
		raw[i] = yamlSymbolAlert{Market: a.Market, Symbol: a.Symbol, Strategies: strategiesYAML(a.Strategies)}
	}
	return raw
}

func templatesFromYAML(raw []yamlAlertTemplate) []AlertTemplate {
	var templates []AlertTemplate
	for _, t := range raw {
		templates = append(templates, AlertTemplate{ID: t.ID, Name: t.Name, Strategies: strategiesFromYAML(t.Strategies)})
	}
	return templates
}

func templatesYAML(templates []AlertTemplate) []yamlAlertTemplate {
	var raw []yamlAlertTemplate
	for _, t := range templates {
		raw = append(raw, yamlAlertTemplate{ID: t.ID, Name: t.Name, Strategies: strategiesYAML(t.Strategies)})
	}
	return raw
}
