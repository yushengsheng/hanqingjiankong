package webpanel

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
	"marketwatch/internal/config"
	"marketwatch/internal/webhook"
)

type AlertStrategyForm struct {
	StrategyForm `yaml:",inline"`
	WebhookID    string `json:"webhook_id" yaml:"webhook_id"`
}
type SymbolAlertForm struct {
	Market     string              `json:"market" yaml:"market"`
	Symbol     string              `json:"symbol" yaml:"symbol"`
	Strategies []AlertStrategyForm `json:"strategies" yaml:"strategies"`
}
type AlertTemplateForm struct {
	ID         string              `json:"id" yaml:"id"`
	Name       string              `json:"name" yaml:"name"`
	Strategies []AlertStrategyForm `json:"strategies" yaml:"strategies"`
}
type WebhookForm struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Configured        bool              `json:"configured"`
	HeadersConfigured bool              `json:"headers_configured"`
	URL               string            `json:"url,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
}

// saveSymbolAlerts changes exactly one observed instrument, under Panel.mu.
func (p *Panel) saveSymbolAlerts(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision   string               `json:"revision"`
		Market     string               `json:"market"`
		Symbol     string               `json:"symbol"`
		Strategies *[]AlertStrategyForm `json:"strategies"`
	}
	if err := decodeAlertInput(w, r, &body); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if body.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	if body.Strategies == nil || len(*body.Strategies) > 10 || (body.Market != "binance" && body.Market != "alpaca") {
		reject(w, 400, "需要有效市场和策略列表，每标的最多10条")
		return
	}
	cfg, err := modernAlertConfig(p.cfg)
	if err != nil {
		reject(w, 400, "当前配置无法转换为逐标的警报")
		return
	}
	symbols := cfg.Markets.Binance.Symbols
	if body.Market == "alpaca" {
		symbols = cfg.Markets.Alpaca.Symbols
	}
	normSymbols := normalizeMarketSymbols([]string{body.Symbol}, body.Market, cfg.EquitySource)
	if len(normSymbols) == 0 {
		reject(w, 400, "请提供有效的标的代码")
		return
	}
	body.Symbol = normSymbols[0]
	found := false
	for _, s := range symbols {
		if s == body.Symbol {
			found = true
		}
	}
	if !found {
		reject(w, 400, "请先把标的加入对应市场关注列表")
		return
	}
	forms := []SymbolAlertForm{}
	for _, a := range p.symbolAlertsForm() {
		if a.Market != body.Market || a.Symbol != body.Symbol {
			forms = append(forms, a)
		}
	}
	if len(*body.Strategies) > 0 {
		for i := range *body.Strategies {
			s := &(*body.Strategies)[i]
			s.Window = normalizeDurationInput(s.Window)
			s.Cooldown = normalizeDurationInput(s.Cooldown)
			s.AnchorTolerance = normalizeDurationInput(s.AnchorTolerance)
			s.MaxPriceAge = normalizeDurationInput(s.MaxPriceAge)
			endpointFound := false
			for _, e := range cfg.Endpoints {
				if e.ID == s.WebhookID {
					endpointFound = true
					if err := validateEndpoint(cfg, e, p.secrets, true); err != nil {
						reject(w, 400, err.Error())
						return
					}
				}
			}
			if !endpointFound {
				reject(w, 400, "请选择已保存的Webhook目标")
				return
			}
		}
		forms = append(forms, SymbolAlertForm{Market: body.Market, Symbol: body.Symbol, Strategies: *body.Strategies})
	}
	raw, err := config.Marshal(cfg)
	if err != nil {
		reject(w, 400, "当前配置无效")
		return
	}
	var doc map[string]any
	if err = yaml.Unmarshal(raw, &doc); err != nil {
		reject(w, 400, "当前配置无效")
		return
	}
	doc["alerts"] = forms
	raw, err = yaml.Marshal(doc)
	if err == nil {
		cfg, err = config.Parse(raw)
	}
	if err != nil {
		reject(w, 400, "警报配置无效，请检查策略参数和目标")
		return
	}
	message := "逐标的警报已保存并自动加载"
	if body.Market == "alpaca" && cfg.EquitySource == "alpaca" && len(*body.Strategies) > 0 && (effective(p.secrets, cfg.Alpaca.KeyEnv) == "" || effective(p.secrets, cfg.Alpaca.SecretEnv) == "") {
		message += "；警报未启用：credentials_required，请配置Alpaca凭据"
	}
	p.saveCandidate(w, cfg, cloneSecrets(p.secrets), message)
}
func (p *Panel) symbolAlertsForm() []SymbolAlertForm {
	forms := []SymbolAlertForm{}
	if p.cfg.Alerts == nil {
		return forms
	}
	for _, a := range *p.cfg.Alerts {
		f := SymbolAlertForm{Market: a.Market, Symbol: a.Symbol, Strategies: []AlertStrategyForm{}}
		for _, s := range a.Strategies {
			f.Strategies = append(f.Strategies, AlertStrategyForm{StrategyForm: StrategyForm{ID: s.ID, Window: s.Window.String(), Direction: s.Direction, Threshold: s.Threshold, Cooldown: s.Cooldown.String(), ResetRatio: s.ResetRatio, AnchorTolerance: s.AnchorTolerance.String(), MaxPriceAge: s.MaxPriceAge.String()}, WebhookID: s.WebhookID})
		}
		forms = append(forms, f)
	}
	return forms
}

// Reject null and duplicate object keys before typed decoding: encoding/json
// otherwise silently turns null strings into empty credentials or reuses last keys.
func decodeAlertInput(w http.ResponseWriter, r *http.Request, target any) error {
	var raw json.RawMessage
	if err := decode(w, r, &raw); err != nil {
		return err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	var scan func() error
	scan = func() error {
		token, err := d.Token()
		if err != nil {
			return err
		}
		if token == nil {
			return errors.New("null is not permitted")
		}
		if delim, ok := token.(json.Delim); ok {
			if delim == '{' {
				seen := map[string]bool{}
				for d.More() {
					key, err := d.Token()
					if err != nil {
						return err
					}
					name, ok := key.(string)
					if !ok || seen[name] {
						return errors.New("duplicate key")
					}
					seen[name] = true
					if err = scan(); err != nil {
						return err
					}
				}
			} else if delim == '[' {
				for d.More() {
					if err = scan(); err != nil {
						return err
					}
				}
			} else {
				return errors.New("invalid delimiter")
			}
			_, err = d.Token()
			return err
		}
		return nil
	}
	if err := scan(); err != nil {
		return errors.New("请求格式无效：不允许空值或重复字段")
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(target); err != nil {
		return errors.New("请求格式无效或包含未知字段")
	}
	return nil
}

var endpointIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$`)

// saveWebhooks runs under Panel.mu and never returns credential values.
func (p *Panel) saveWebhooks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision string `json:"revision"`
		Webhooks *[]struct {
			ID      string            `json:"id"`
			Name    string            `json:"name"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"webhooks"`
	}
	if err := decodeAlertInput(w, r, &body); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if body.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	if body.Webhooks == nil || len(*body.Webhooks) > 20 {
		reject(w, 400, "需要完整Webhook列表，最多20个目标")
		return
	}
	cfg, err := modernAlertConfig(p.cfg)
	if err != nil {
		reject(w, 400, "当前配置无法转换为逐标的警报")
		return
	}
	old := map[string]config.Endpoint{}
	for _, e := range cfg.Endpoints {
		old[e.ID] = e
	}
	endpoints := []config.Endpoint{}
	secrets := cloneSecrets(p.secrets)
	seen := map[string]bool{}
	for _, f := range *body.Webhooks {
		if !endpointIDPattern.MatchString(f.ID) || seen[f.ID] {
			reject(w, 400, "Webhook标识无效或重复")
			return
		}
		seen[f.ID] = true
		e, exists := old[f.ID]
		if !exists {
			if f.URL == "" {
				reject(w, 400, "新增Webhook必须填写URL")
				return
			}
			envID := strings.ReplaceAll(f.ID, "-", "")
			e = config.Endpoint{ID: f.ID, URLEnv: "MARKET_WEBHOOK_" + envID + "_URL", HeadersEnv: "MARKET_WEBHOOK_" + envID + "_HEADERS"}
			// Never inherit unrelated process credentials for a new destination.
			secrets[e.URLEnv] = ""
			secrets[e.HeadersEnv] = ""
		}
		e.Name = strings.TrimSpace(f.Name)
		if e.Name == "" || len([]rune(e.Name)) > 80 {
			reject(w, 400, "Webhook名称需要1至80个字符")
			return
		}
		if f.URL != "" {
			secrets[e.URLEnv] = f.URL
		}
		if f.Headers != nil {
			raw, _ := json.Marshal(f.Headers)
			secrets[e.HeadersEnv] = string(raw)
		}
		if err := validateEndpoint(cfg, e, secrets, !exists); err != nil {
			reject(w, 400, err.Error())
			return
		}
		endpoints = append(endpoints, e)
	}
	for _, a := range *cfg.Alerts {
		for _, s := range a.Strategies {
			if !seen[s.WebhookID] {
				reject(w, 400, "Webhook仍被警报使用，请先解除选择再删除")
				return
			}
		}
	}
	retainedKeys := map[string]bool{}
	for _, e := range endpoints {
		retainedKeys[e.URLEnv] = true
		retainedKeys[e.HeadersEnv] = true
	}
	for id, e := range old {
		if !seen[id] {
			if !retainedKeys[e.URLEnv] {
				delete(secrets, e.URLEnv)
			}
			if !retainedKeys[e.HeadersEnv] {
				delete(secrets, e.HeadersEnv)
			}
		}
	}
	cfg, err = replaceAlertConfig(cfg, *cfg.Alerts, endpoints)
	if err != nil {
		reject(w, 400, "Webhook配置无效或秘密存储名称冲突")
		return
	}
	p.saveCandidate(w, cfg, secrets, "Webhook已保存并自动加载")
}

func validateEndpoint(cfg config.Config, e config.Endpoint, secrets map[string]string, required bool) error {
	rawURL := effective(secrets, e.URLEnv)
	rawHeaders := effective(secrets, e.HeadersEnv)
	if len(rawURL) > maxWebhookURLBytes || len(rawHeaders) > maxWebhookHeaderBytes {
		return errors.New("Webhook URL或请求头过长")
	}
	if rawURL == "" {
		if required {
			return errors.New("请先保存所选Webhook地址")
		}
		return nil
	}
	headers := map[string]string{}
	if rawHeaders != "" && json.Unmarshal([]byte(rawHeaders), &headers) != nil {
		return errors.New("Webhook请求头必须是JSON字符串映射")
	}
	if _, err := webhook.New(rawURL, headers, cfg.Webhook.Timeout, cfg.Webhook.AllowHTTP); err != nil {
		return errors.New("Webhook URL或请求头不安全，需要HTTPS")
	}
	return nil
}

func (p *Panel) webhooksForm() []WebhookForm {
	forms := []WebhookForm{}
	cfg, err := modernAlertConfig(p.cfg)
	if err != nil {
		return forms
	}
	for _, e := range cfg.Endpoints {
		forms = append(forms, WebhookForm{ID: e.ID, Name: e.Name, Configured: effective(p.secrets, e.URLEnv) != "", HeadersConfigured: effective(p.secrets, e.HeadersEnv) != ""})
	}
	return forms
}

func (p *Panel) templatesForm() []AlertTemplateForm {
	forms := []AlertTemplateForm{}
	for _, t := range p.cfg.Templates {
		f := AlertTemplateForm{ID: t.ID, Name: t.Name, Strategies: []AlertStrategyForm{}}
		for _, s := range t.Strategies {
			f.Strategies = append(f.Strategies, AlertStrategyForm{
				StrategyForm: StrategyForm{
					ID:              s.ID,
					Window:          s.Window.String(),
					Direction:       s.Direction,
					Threshold:       s.Threshold,
					Cooldown:        s.Cooldown.String(),
					ResetRatio:      s.ResetRatio,
					AnchorTolerance: s.AnchorTolerance.String(),
					MaxPriceAge:     s.MaxPriceAge.String(),
				},
				WebhookID: s.WebhookID,
			})
		}
		forms = append(forms, f)
	}
	return forms
}

func (p *Panel) saveAlertTemplates(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision  string               `json:"revision"`
		Templates *[]AlertTemplateForm `json:"templates"`
	}
	if err := decodeAlertInput(w, r, &body); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if body.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	if body.Templates == nil || len(*body.Templates) > 30 {
		reject(w, 400, "模板列表无效，最多30个模板")
		return
	}
	cfg, err := modernAlertConfig(p.cfg)
	if err != nil {
		reject(w, 400, "当前配置无法转换为逐标的警报")
		return
	}
	forms := make([]AlertTemplateForm, 0, len(*body.Templates))
	seen := map[string]bool{}
	for _, t := range *body.Templates {
		name := strings.TrimSpace(t.Name)
		if name == "" || len([]rune(name)) > 80 {
			reject(w, 400, "模板名称需要1至80个字符")
			return
		}
		if !endpointIDPattern.MatchString(t.ID) || seen[t.ID] {
			reject(w, 400, "模板标识无效或重复")
			return
		}
		seen[t.ID] = true
		if len(t.Strategies) > 10 {
			reject(w, 400, "每个模板最多10条策略")
			return
		}
		forms = append(forms, AlertTemplateForm{ID: t.ID, Name: name, Strategies: t.Strategies})
	}

	raw, err := config.Marshal(cfg)
	if err != nil {
		reject(w, 400, "当前配置无效")
		return
	}
	var doc map[string]any
	if err = yaml.Unmarshal(raw, &doc); err != nil {
		reject(w, 400, "当前配置无效")
		return
	}
	doc["templates"] = forms
	raw, err = yaml.Marshal(doc)
	if err == nil {
		cfg, err = config.Parse(raw)
	}
	if err != nil {
		reject(w, 400, "模板配置验证失败: "+err.Error())
		return
	}

	p.saveCandidate(w, cfg, cloneSecrets(p.secrets), "警报模板已保存")
}

func modernAlertConfig(base config.Config) (config.Config, error) {
	return config.UpgradeToSymbolAlerts(base)
}

func replaceAlertConfig(base config.Config, alerts []config.SymbolAlert, endpoints []config.Endpoint) (config.Config, error) {
	return config.WithAlerts(base, alerts, endpoints)
}
