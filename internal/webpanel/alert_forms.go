package webpanel

import (
	"strings"

	"marketwatch/internal/config"
)

// Both alert editors use the same wire format. The UI accepts localized
// durations. Only config owns the duration grammar and condition constraints.
type AlertStrategyForm struct {
	ID              string  `json:"id"`
	Window          string  `json:"window"`
	Direction       string  `json:"direction"`
	Threshold       float64 `json:"threshold_percent"`
	Cooldown        string  `json:"cooldown"`
	ResetRatio      float64 `json:"reset_ratio"`
	AnchorTolerance string  `json:"anchor_tolerance"`
	MaxPriceAge     string  `json:"max_price_age"`
	WebhookID       string  `json:"webhook_id"`
	Paused          bool    `json:"paused,omitempty"`
}
type SymbolAlertForm struct {
	Market     string              `json:"market"`
	Symbol     string              `json:"symbol"`
	Strategies []AlertStrategyForm `json:"strategies"`
}
type AlertTemplateForm struct {
	ID         string              `json:"id"`
	Name       string              `json:"name"`
	Strategies []AlertStrategyForm `json:"strategies"`
}

func parseConditions(forms []AlertStrategyForm) ([]config.AlertStrategy, error) {
	conditions := make([]config.AlertStrategy, len(forms))
	for i, f := range forms {
		s := config.Strategy{ID: f.ID, Direction: f.Direction, Threshold: f.Threshold, ResetRatio: f.ResetRatio}
		var err error
		if s.Window, err = config.ParseDuration(normalizeDurationInput(f.Window)); err != nil {
			return nil, err
		}
		if s.Cooldown, err = config.ParseDuration(normalizeDurationInput(f.Cooldown)); err != nil {
			return nil, err
		}
		if s.AnchorTolerance, err = config.ParseDuration(normalizeDurationInput(f.AnchorTolerance)); err != nil {
			return nil, err
		}
		if s.MaxPriceAge, err = config.ParseDuration(normalizeDurationInput(f.MaxPriceAge)); err != nil {
			return nil, err
		}
		conditions[i] = config.AlertStrategy{Strategy: s, WebhookID: f.WebhookID, Paused: f.Paused}
	}
	return conditions, nil
}

func (f AlertTemplateForm) parse() (config.AlertTemplate, error) {
	conditions, err := parseConditions(f.Strategies)
	return config.AlertTemplate{ID: f.ID, Name: strings.TrimSpace(f.Name), Strategies: conditions}, err
}

func conditionForms(conditions []config.AlertStrategy) []AlertStrategyForm {
	forms := make([]AlertStrategyForm, len(conditions))
	for i, s := range conditions {
		forms[i] = AlertStrategyForm{
			ID: s.ID, Window: s.Window.String(), Direction: s.Direction, Threshold: s.Threshold,
			Cooldown: s.Cooldown.String(), ResetRatio: s.ResetRatio, AnchorTolerance: s.AnchorTolerance.String(), MaxPriceAge: s.MaxPriceAge.String(),
			WebhookID: s.WebhookID, Paused: s.Paused,
		}
	}
	return forms
}

func (p *Panel) symbolAlertsForm() []SymbolAlertForm {
	forms := make([]SymbolAlertForm, len(p.cfg.Alerts))
	for i, a := range p.cfg.Alerts {
		forms[i] = SymbolAlertForm{Market: a.Market, Symbol: a.Symbol, Strategies: conditionForms(a.Strategies)}
	}
	return forms
}

func (p *Panel) templatesForm() []AlertTemplateForm {
	forms := make([]AlertTemplateForm, len(p.cfg.Templates))
	for i, t := range p.cfg.Templates {
		forms[i] = AlertTemplateForm{ID: t.ID, Name: t.Name, Strategies: conditionForms(t.Strategies)}
	}
	return forms
}
