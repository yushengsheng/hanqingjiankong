// Package config loads the monitor's YAML configuration without resolving secrets.
package config

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"marketwatch/internal/model"
)

// Config contains validated runtime settings. Credentials are environment names,
// never values; loading a configuration does not read those environment variables.
// Rules are compiled from the per-symbol Alerts and never serialized.
type Config struct {
	PollInterval     time.Duration
	RequestTimeout   time.Duration
	HistoryRetention time.Duration
	Database         string
	DryRun           bool
	Rules            []model.Rule
	Markets          *MarketsConfig
	Alerts           []SymbolAlert
	Endpoints        []Endpoint
	DefaultWebhookID string
	Templates        []AlertTemplate
	EquitySource     string
	Binance          BinanceConfig
	Webhook          WebhookConfig
}

type BinanceConfig struct {
	BaseURL     string `yaml:"base_url"`
	FuturesURL  string `yaml:"futures_url"`
	StocksWSURL string `yaml:"stocks_ws_url"`
}

type WebhookConfig struct {
	Timeout       time.Duration
	TTL           time.Duration
	MaxAttempts   int
	RetryInterval time.Duration
	AllowHTTP     bool
	RetryUnsafe   bool
}

const (
	MaxSymbolsPerMarket = 100
	MaxAlertConditions  = 500
	MaxConditionsPerSet = 10
	MaxEndpoints        = 20
	MaxTemplates        = 30
	MaxDisplayName      = 80
	defaultStocksWSURL  = "wss://nbstream.binance.com/equity"
)

var (
	idPattern     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)
	symbolPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.-]{0,31}$`)
	envPattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// ValidID checks the shared identifier syntax for conditions, templates and destinations.
func ValidID(value string) bool { return idPattern.MatchString(value) }

func validateURL(name, value string) error {
	// Never return the raw value or url.Parse error: either can contain secrets.
	invalid := func() error {
		return fmt.Errorf("%s must be an absolute HTTPS URL (or loopback HTTP for tests) without userinfo, query or fragment", name)
	}
	u, err := url.Parse(value)
	if !utf8.ValidString(value) || err != nil || u.Hostname() == "" || u.Opaque != "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || strings.Contains(value, "#") {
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

// WithProviderDefaults supplies the stock feed for programmatic configurations.
// Parse still rejects an explicitly empty URL in a YAML document.
func WithProviderDefaults(c Config) Config {
	if c.Binance.StocksWSURL == "" {
		c.Binance.StocksWSURL = defaultStocksWSURL
	}
	return c
}

func validateStocksWSURL(value string) error {
	// Reuse the same strict host/port/path policy without exposing raw URLs.
	u, err := url.Parse(value)
	if utf8.ValidString(value) && err == nil && !strings.Contains(value, "#") && (u.Scheme == "wss" || u.Scheme == "ws") {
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
	if c.EquitySource != "binance_futures" && c.EquitySource != "binance_stocks" {
		return fmt.Errorf("equity_source must be binance_futures or binance_stocks")
	}
	if err := validateStocksWSURL(c.Binance.StocksWSURL); err != nil {
		return err
	}
	for _, endpoint := range []struct{ name, value string }{
		{"binance.base_url", c.Binance.BaseURL},
		{"binance.futures_url", c.Binance.FuturesURL},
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
	if strings.TrimSpace(c.Database) == "" || !utf8.ValidString(c.Database) {
		return fmt.Errorf("database must be nonempty UTF-8 text")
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
	return nil
}
