package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"strings"
	"time"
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

// Strategy contains the condition parameters shared by alerts and templates.
type Strategy struct {
	ID              string
	Window          time.Duration
	Threshold       float64
	Direction       string
	Cooldown        time.Duration
	ResetRatio      float64
	AnchorTolerance time.Duration
	MaxPriceAge     time.Duration
}

// AlertStrategy selects one named destination for a condition.
type AlertStrategy struct {
	Strategy
	WebhookID string
	Paused    bool
}

// Endpoint holds secret environment names, never credential values.
type Endpoint struct {
	ID         string `yaml:"id"`
	Name       string `yaml:"name"`
	URLEnv     string `yaml:"url_env"`
	HeadersEnv string `yaml:"headers_env"`
}

func expandAlerts(alerts []SymbolAlert) []model.Rule {
	count := 0
	for _, a := range alerts {
		for i := range a.Strategies {
			if !a.Strategies[i].Paused {
				count++
			}
		}
	}
	if count == 0 {
		return nil
	}
	rules := make([]model.Rule, 0, count)
	for _, a := range alerts {
		for _, s := range a.Strategies {
			if s.Paused {
				continue
			}
			// Keep the persisted identity stable across edits and target changes.
			hash := sha256.Sum256([]byte(a.Market + "\x00" + a.Symbol + "\x00" + s.ID))
			id := "g-" + hex.EncodeToString(hash[:])
			rules = append(rules, model.Rule{
				ID: id, Market: a.Market, Symbol: a.Symbol, Window: s.Window,
				Threshold: s.Threshold, Direction: s.Direction, Cooldown: s.Cooldown, ResetRatio: s.ResetRatio,
				AnchorTolerance: s.AnchorTolerance, MaxPriceAge: s.MaxPriceAge, WebhookID: s.WebhookID,
			})
		}
	}
	return rules
}

// WithAlerts returns a validated, independent modern configuration.
func WithAlerts(base Config, alerts []SymbolAlert, endpoints []Endpoint) (Config, error) {
	if base.Markets == nil {
		return Config{}, fmt.Errorf("alerts require markets observation lists")
	}
	base.Alerts = alerts
	base.Endpoints = endpoints
	return WithMarkets(base, *base.Markets)
}

// All condition lists use the same validation. Templates may omit the
// destination for later selection, but only a live instrument can be paused.
func validateConditions(prefix string, list []AlertStrategy, endpoints map[string]bool, retention time.Duration, template bool) error {
	if len(list) > MaxConditionsPerSet {
		return fmt.Errorf("%s.strategies must contain at most %d conditions", prefix, MaxConditionsPerSet)
	}
	seen := make(map[string]bool, len(list))
	for j, s := range list {
		if template && s.Paused {
			return fmt.Errorf("%s.strategies[%d] cannot be paused", prefix, j)
		}
		if seen[s.ID] {
			return fmt.Errorf("%s.strategies[%d].id must be unique", prefix, j)
		}
		seen[s.ID] = true
		if (!template || s.WebhookID != "") && !endpoints[s.WebhookID] {
			return fmt.Errorf("%s.strategies[%d].webhook_id must reference an endpoint", prefix, j)
		}
		if err := s.validate(fmt.Sprintf("%s.strategies[%d]", prefix, j), retention); err != nil {
			return err
		}
	}
	return nil
}

func (c Config) validateAlerts(observed map[string]bool, endpoints map[string]bool) error {
	total := 0
	for i, a := range c.Alerts {
		key := a.Market + "/" + a.Symbol
		if !observed[key] {
			return fmt.Errorf("alerts[%d] must identify a unique observed market/symbol", i)
		}
		delete(observed, key)
		if err := validateConditions(fmt.Sprintf("alerts[%d]", i), a.Strategies, endpoints, c.HistoryRetention, false); err != nil {
			return err
		}
		total += len(a.Strategies)
	}
	if total > MaxAlertConditions {
		return fmt.Errorf("alerts must contain at most %d conditions", MaxAlertConditions)
	}
	if len(c.Templates) > MaxTemplates {
		return fmt.Errorf("templates must contain at most %d entries", MaxTemplates)
	}
	ids := map[string]bool{}
	for i, t := range c.Templates {
		if !ValidID(t.ID) || ids[t.ID] {
			return fmt.Errorf("templates[%d].id must be valid and unique", i)
		}
		ids[t.ID] = true
		if !ValidName(t.Name) {
			return fmt.Errorf("templates[%d].name must contain 1..%d characters", i, MaxDisplayName)
		}
		if err := validateConditions(fmt.Sprintf("templates[%d]", i), t.Strategies, endpoints, c.HistoryRetention, true); err != nil {
			return err
		}
	}
	return nil
}

// ValidName checks the display name shared by Webhooks and templates.
func ValidName(value string) bool {
	n := utf8.RuneCountInString(strings.TrimSpace(value))
	return n >= 1 && n <= MaxDisplayName && utf8.ValidString(value)
}

func (r Strategy) validate(prefix string, retention time.Duration) error {
	if !ValidID(r.ID) {
		return fmt.Errorf("%s.id must be 1..128 ASCII letters, digits, underscores or hyphens, starting with a letter or digit", prefix)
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
	if retention <= r.Window || retention-r.Window <= r.AnchorTolerance {
		return fmt.Errorf("history_retention must exceed %s.window + anchor_tolerance", prefix)
	}
	return nil
}

func (c Config) endpointIDs() (map[string]bool, error) {
	if len(c.Endpoints) > MaxEndpoints {
		return nil, fmt.Errorf("endpoints must contain at most %d destinations", MaxEndpoints)
	}
	ids := map[string]bool{}
	envs := map[string]bool{}
	for i, e := range c.Endpoints {
		if !ValidID(e.ID) || ids[e.ID] {
			return nil, fmt.Errorf("endpoints[%d].id must be valid and unique", i)
		}
		ids[e.ID] = true
		if !ValidName(e.Name) {
			return nil, fmt.Errorf("endpoints[%d].name must contain 1..%d characters", i, MaxDisplayName)
		}
		for _, env := range []string{e.URLEnv, e.HeadersEnv} {
			if !envPattern.MatchString(env) || envs[env] {
				return nil, fmt.Errorf("endpoints[%d] secret environment names must be valid, distinct and not reused", i)
			}
			envs[env] = true
		}
	}
	if c.DefaultWebhookID != "" && !ids[c.DefaultWebhookID] {
		return nil, fmt.Errorf("default_webhook_id must reference an endpoint")
	}
	return ids, nil
}
