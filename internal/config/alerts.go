package config

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"marketwatch/internal/model"
)

// SymbolAlert defines conditions for one observed instrument only.
type SymbolAlert struct {
	Market     string
	Symbol     string
	Strategies []AlertStrategy
}

// AlertTemplate defines a reusable condition template.
type AlertTemplate struct {
	ID         string
	Name       string
	Strategies []AlertStrategy
}

type yamlAlertTemplate struct {
	ID         string              `yaml:"id"`
	Name       string              `yaml:"name"`
	Strategies []yamlAlertStrategy `yaml:"strategies"`
}

// AlertStrategy selects one named destination for a condition.
type AlertStrategy struct {
	Strategy
	WebhookID string
}

// Endpoint holds secret environment names, never credential values.
type Endpoint struct {
	ID         string `yaml:"id"`
	Name       string `yaml:"name"`
	URLEnv     string `yaml:"url_env"`
	HeadersEnv string `yaml:"headers_env"`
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
}

func alertsFromYAML(raw []yamlSymbolAlert) []SymbolAlert {
	alerts := make([]SymbolAlert, 0, len(raw))
	for _, a := range raw {
		alert := SymbolAlert{Market: a.Market, Symbol: a.Symbol, Strategies: []AlertStrategy{}}
		for _, s := range a.Strategies {
			r := yamlRule{ID: s.ID, Window: s.Window, Threshold: s.Threshold, Direction: s.Direction, Cooldown: s.Cooldown, ResetRatio: s.ResetRatio, AnchorTolerance: s.AnchorTolerance, MaxPriceAge: s.MaxPriceAge}.rule()
			alert.Strategies = append(alert.Strategies, AlertStrategy{Strategy: strategyFromRule(r), WebhookID: s.WebhookID})
		}
		alerts = append(alerts, alert)
	}
	return alerts
}

func alertsYAML(alerts []SymbolAlert) []yamlSymbolAlert {
	raw := make([]yamlSymbolAlert, 0, len(alerts))
	for _, a := range alerts {
		alert := yamlSymbolAlert{Market: a.Market, Symbol: a.Symbol, Strategies: []yamlAlertStrategy{}}
		for _, s := range a.Strategies {
			cd, rr, at, ma := duration(s.Cooldown), s.ResetRatio, duration(s.AnchorTolerance), duration(s.MaxPriceAge)
			alert.Strategies = append(alert.Strategies, yamlAlertStrategy{ID: s.ID, Window: duration(s.Window), Threshold: s.Threshold, Direction: s.Direction, Cooldown: &cd, ResetRatio: &rr, AnchorTolerance: &at, MaxPriceAge: &ma, WebhookID: s.WebhookID})
		}
		raw = append(raw, alert)
	}
	return raw
}

func templatesFromYAML(raw []yamlAlertTemplate) []AlertTemplate {
	if len(raw) == 0 {
		return nil
	}
	templates := make([]AlertTemplate, 0, len(raw))
	for _, t := range raw {
		tpl := AlertTemplate{ID: t.ID, Name: t.Name, Strategies: []AlertStrategy{}}
		for _, s := range t.Strategies {
			r := yamlRule{ID: s.ID, Window: s.Window, Threshold: s.Threshold, Direction: s.Direction, Cooldown: s.Cooldown, ResetRatio: s.ResetRatio, AnchorTolerance: s.AnchorTolerance, MaxPriceAge: s.MaxPriceAge}.rule()
			tpl.Strategies = append(tpl.Strategies, AlertStrategy{Strategy: strategyFromRule(r), WebhookID: s.WebhookID})
		}
		templates = append(templates, tpl)
	}
	return templates
}

func templatesYAML(templates []AlertTemplate) []yamlAlertTemplate {
	if len(templates) == 0 {
		return nil
	}
	raw := make([]yamlAlertTemplate, 0, len(templates))
	for _, t := range templates {
		tpl := yamlAlertTemplate{ID: t.ID, Name: t.Name, Strategies: []yamlAlertStrategy{}}
		for _, s := range t.Strategies {
			cd, rr, at, ma := duration(s.Cooldown), s.ResetRatio, duration(s.AnchorTolerance), duration(s.MaxPriceAge)
			tpl.Strategies = append(tpl.Strategies, yamlAlertStrategy{ID: s.ID, Window: duration(s.Window), Threshold: s.Threshold, Direction: s.Direction, Cooldown: &cd, ResetRatio: &rr, AnchorTolerance: &at, MaxPriceAge: &ma, WebhookID: s.WebhookID})
		}
		raw = append(raw, tpl)
	}
	return raw
}

func expandAlerts(alerts []SymbolAlert) []model.Rule {
	var rules []model.Rule
	for _, a := range alerts {
		for _, s := range a.Strategies {
			r := s.Strategy.rule(a.Market, a.Symbol)
			r.WebhookID = s.WebhookID
			rules = append(rules, r)
		}
	}
	return rules
}

// WithAlerts returns a validated, independent modern configuration.
func WithAlerts(base Config, alerts []SymbolAlert, endpoints []Endpoint) (Config, error) {
	if base.Markets == nil {
		return Config{}, fmt.Errorf("alerts require markets observation lists")
	}
	owned := make([]SymbolAlert, 0, len(alerts))
	for _, a := range alerts {
		a.Strategies = append([]AlertStrategy{}, a.Strategies...)
		owned = append(owned, a)
	}
	base.Alerts = &owned
	base.Endpoints = append([]Endpoint(nil), endpoints...)
	base.Templates = append([]AlertTemplate(nil), base.Templates...)
	if base.Extreme != nil {
		ext := *base.Extreme
		base.Extreme = &ext
	}
	return WithMarkets(base, *base.Markets)
}

// UpgradeToSymbolAlerts explicitly discards legacy shared conditions.
func UpgradeToSymbolAlerts(base Config) (Config, error) {
	base = WithProviderDefaults(base)
	if base.Alerts != nil {
		return WithAlerts(base, *base.Alerts, base.Endpoints)
	}
	if err := base.validateRuntime(); err != nil {
		return Config{}, err
	}
	markets := MarketsConfig{}
	if base.Markets != nil {
		markets.Binance.Symbols = append([]string{}, base.Markets.Binance.Symbols...)
		markets.Alpaca.Symbols = append([]string{}, base.Markets.Alpaca.Symbols...)
	} else {
		if err := base.validateRules(); err != nil {
			return Config{}, err
		}
		seen := map[string]bool{}
		for _, r := range base.Rules {
			key := r.Market + "/" + r.Symbol
			if seen[key] {
				continue
			}
			seen[key] = true
			g := &markets.Binance
			if r.Market == "alpaca" {
				g = &markets.Alpaca
			}
			g.Symbols = append(g.Symbols, r.Symbol)
		}
	}
	base.Markets = &markets
	endpoints := base.Endpoints
	if len(endpoints) == 0 {
		endpoints = []Endpoint{{ID: "default", Name: "原有通知", URLEnv: base.Webhook.URLEnv, HeadersEnv: base.Webhook.HeadersEnv}}
	}
	return WithAlerts(base, []SymbolAlert{}, endpoints)
}

func validateSymbolAlerts(base Config, alerts []SymbolAlert, endpoints []Endpoint) error {
	if base.Markets == nil {
		return fmt.Errorf("alerts require markets observation lists")
	}
	if len(base.Markets.Binance.Strategies) != 0 || len(base.Markets.Alpaca.Strategies) != 0 {
		return fmt.Errorf("alerts must not coexist with market strategies")
	}
	if err := validateEndpoints(base, endpoints); err != nil {
		return err
	}
	ids := map[string]bool{}
	for _, e := range endpoints {
		ids[e.ID] = true
	}
	observed := map[string]bool{}
	for _, s := range base.Markets.Binance.Symbols {
		observed["binance/"+s] = true
	}
	for _, s := range base.Markets.Alpaca.Symbols {
		observed["alpaca/"+s] = true
	}
	seen := map[string]bool{}
	total := 0
	for i, a := range alerts {
		key := a.Market + "/" + a.Symbol
		if !observed[key] || seen[key] {
			return fmt.Errorf("alerts[%d] must identify a unique observed market/symbol", i)
		}
		seen[key] = true
		if len(a.Strategies) > 10 {
			return fmt.Errorf("alerts[%d].strategies must contain at most 10 conditions", i)
		}
		strategyIDs := map[string]bool{}
		for j, s := range a.Strategies {
			if strategyIDs[s.ID] {
				return fmt.Errorf("alerts[%d].strategies[%d].id must be unique within the instrument", i, j)
			}
			strategyIDs[s.ID] = true
			if !ids[s.WebhookID] {
				return fmt.Errorf("alerts[%d].strategies[%d].webhook_id must reference an endpoint", i, j)
			}
			r := s.Strategy.rule(a.Market, a.Symbol)
			r.ID = s.ID
			r.WebhookID = s.WebhookID
			check := base
			check.Rules = []model.Rule{r}
			if err := check.validateRules(); err != nil {
				return fmt.Errorf("alerts[%d].strategies[%d]: %w", i, j, err)
			}
		}
		total += len(a.Strategies)
	}
	if total > 500 {
		return fmt.Errorf("alerts must contain at most 500 conditions")
	}
	return nil
}

func validateEndpoints(base Config, endpoints []Endpoint) error {
	if len(endpoints) > 20 {
		return fmt.Errorf("endpoints must contain at most 20 destinations")
	}
	ids := map[string]bool{}
	envs := map[string]bool{base.Alpaca.KeyEnv: true, base.Alpaca.SecretEnv: true}
	for i, e := range endpoints {
		if !idPattern.MatchString(e.ID) || ids[e.ID] {
			return fmt.Errorf("endpoints[%d].id must be valid and unique", i)
		}
		ids[e.ID] = true
		if n := utf8.RuneCountInString(strings.TrimSpace(e.Name)); n < 1 || n > 80 {
			return fmt.Errorf("endpoints[%d].name must contain 1..80 characters", i)
		}
		for _, env := range []string{e.URLEnv, e.HeadersEnv} {
			if !envPattern.MatchString(env) || envs[env] {
				return fmt.Errorf("endpoints[%d] secret environment names must be valid, distinct and not reused", i)
			}
			envs[env] = true
		}
	}
	return nil
}

// ValidateTemplates validates reusable template definitions.
func ValidateTemplates(base Config, templates []AlertTemplate, endpoints []Endpoint) error {
	if len(templates) > 30 {
		return fmt.Errorf("templates must contain at most 30 entries")
	}
	ids := map[string]bool{}
	endpointIDs := map[string]bool{}
	for _, e := range endpoints {
		endpointIDs[e.ID] = true
	}
	for i, t := range templates {
		if !idPattern.MatchString(t.ID) || ids[t.ID] {
			return fmt.Errorf("templates[%d].id must be valid and unique", i)
		}
		ids[t.ID] = true
		if n := utf8.RuneCountInString(strings.TrimSpace(t.Name)); n < 1 || n > 80 {
			return fmt.Errorf("templates[%d].name must contain 1..80 characters", i)
		}
		if len(t.Strategies) > 10 {
			return fmt.Errorf("templates[%d].strategies must contain at most 10 conditions", i)
		}
		stratIDs := map[string]bool{}
		for j, s := range t.Strategies {
			if !idPattern.MatchString(s.ID) || stratIDs[s.ID] {
				return fmt.Errorf("templates[%d].strategies[%d].id must be valid and unique within template", i, j)
			}
			stratIDs[s.ID] = true
			if s.WebhookID != "" && !endpointIDs[s.WebhookID] {
				return fmt.Errorf("templates[%d].strategies[%d].webhook_id must reference an endpoint", i, j)
			}
			r := s.Strategy.rule("binance", "BTCUSDT")
			r.ID = s.ID
			r.WebhookID = s.WebhookID
			check := base
			check.Endpoints = endpoints
			if s.WebhookID == "" {
				check.Alerts = nil
			}
			check.Rules = []model.Rule{r}
			if err := check.validateRules(); err != nil {
				return fmt.Errorf("templates[%d].strategies[%d]: %w", i, j, err)
			}
		}
	}
	return nil
}
