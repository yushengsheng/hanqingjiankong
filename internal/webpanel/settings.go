package webpanel

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"
	"marketwatch/internal/config"
	"marketwatch/internal/webhook"
)

const (
	maxManagedStateBytes  = 256 << 10
	maxWebhookURLBytes    = 8192
	maxCredentialBytes    = 4096
	maxWebhookHeaderBytes = 16 << 10
)

type StrategyForm struct {
	ID              string  `json:"id" yaml:"id"`
	Window          string  `json:"window" yaml:"window"`
	Direction       string  `json:"direction" yaml:"direction"`
	Threshold       float64 `json:"threshold_percent" yaml:"threshold_percent"`
	Cooldown        string  `json:"cooldown" yaml:"cooldown"`
	ResetRatio      float64 `json:"reset_ratio" yaml:"reset_ratio"`
	AnchorTolerance string  `json:"anchor_tolerance" yaml:"anchor_tolerance"`
	MaxPriceAge     string  `json:"max_price_age" yaml:"max_price_age"`
}
type MarketForm struct {
	Symbols    []string       `json:"symbols" yaml:"symbols"`
	Strategies []StrategyForm `json:"strategies" yaml:"strategies"`
}
type MarketsForm struct {
	Binance MarketForm `json:"binance" yaml:"binance"`
	Alpaca  MarketForm `json:"alpaca" yaml:"alpaca"`
}
type Settings struct {
	EquitySource      string                `json:"equity_source"`
	Revision          string                `json:"revision"`
	PollInterval      string                `json:"poll_interval"`
	DryRun            bool                  `json:"dry_run"`
	WebhookConfigured bool                  `json:"webhook_configured"`
	AlpacaConfigured  bool                  `json:"alpaca_configured"`
	Markets           *MarketsForm          `json:"markets"`
	Alerts            []SymbolAlertForm     `json:"alerts"`
	Webhooks          []WebhookForm         `json:"webhooks"`
	Templates         []AlertTemplateForm   `json:"templates"`
	Extreme           *config.ExtremeConfig `json:"extreme,omitempty"`
	StockExtreme      *config.ExtremeConfig `json:"stock_extreme,omitempty"`
	MigrationNote     string                `json:"migration_note,omitempty"`
	WebhookURL        string                `json:"webhook_url,omitempty"`
	WebhookHeaders    map[string]string     `json:"webhook_headers,omitempty"`
	AlpacaKey         string                `json:"alpaca_key,omitempty"`
	AlpacaSecret      string                `json:"alpaca_secret,omitempty"`
	ClearWebhook      bool                  `json:"clear_webhook,omitempty"`
}
type savedState struct {
	Version int               `json:"version"`
	Config  string            `json:"config"`
	Secrets map[string]string `json:"secrets"`
}

func effective(s map[string]string, k string) string {
	if v, ok := s[k]; ok {
		return v
	}
	return os.Getenv(k)
}

// Enforce the same byte limits for incoming and restored managed credentials.
// Error messages intentionally contain neither secret names nor values.
func validateSecretLengths(cfg config.Config, secrets map[string]string) error {
	for _, field := range []struct {
		name  string
		limit int
	}{
		{cfg.Webhook.URLEnv, maxWebhookURLBytes},
		{cfg.Webhook.HeadersEnv, maxWebhookHeaderBytes},
		{cfg.Alpaca.KeyEnv, maxCredentialBytes},
		{cfg.Alpaca.SecretEnv, maxCredentialBytes},
	} {
		if len(secrets[field.name]) > field.limit {
			return errors.New("凭据过长：Webhook URL最多8192字节，API凭据各4096字节，请求头JSON最多16KiB")
		}
	}
	for _, endpoint := range cfg.Endpoints {
		if len(secrets[endpoint.URLEnv]) > maxWebhookURLBytes || len(secrets[endpoint.HeadersEnv]) > maxWebhookHeaderBytes {
			return errors.New("通知地址或请求头过长")
		}
	}
	return nil
}
func groupForm(g config.MarketGroup) MarketForm {
	result := MarketForm{Symbols: append([]string{}, g.Symbols...), Strategies: []StrategyForm{}}
	for _, s := range g.Strategies {
		result.Strategies = append(result.Strategies, StrategyForm{ID: s.ID, Window: s.Window.String(), Direction: s.Direction, Threshold: s.Threshold, Cooldown: s.Cooldown.String(), ResetRatio: s.ResetRatio, AnchorTolerance: s.AnchorTolerance.String(), MaxPriceAge: s.MaxPriceAge.String()})
	}
	return result
}
func (p *Panel) publicSettings() Settings {
	cfg, err := config.Grouped(p.cfg)
	d := Settings{EquitySource: p.cfg.EquitySource, Revision: p.revision, Alerts: p.symbolAlertsForm(), Webhooks: p.webhooksForm(), Templates: p.templatesForm(), PollInterval: p.cfg.PollInterval.String(), DryRun: p.cfg.DryRun, WebhookConfigured: effective(p.secrets, p.cfg.Webhook.URLEnv) != "", AlpacaConfigured: effective(p.secrets, p.cfg.Alpaca.KeyEnv) != "" && effective(p.secrets, p.cfg.Alpaca.SecretEnv) != ""}
	if err == nil && cfg.Markets != nil {
		d.Markets = &MarketsForm{Binance: groupForm(cfg.Markets.Binance), Alpaca: groupForm(cfg.Markets.Alpaca)}
	}
	if p.cfg.Markets == nil {
		d.MigrationNote = "原逐标的规则已按市场归并；保存后同一市场的所有关注标的共用这些策略，请检查合并结果。"
	}
	if p.cfg.Extreme != nil {
		ext := *p.cfg.Extreme
		d.Extreme = &ext
	}
	stock := config.StockExtremeConfig(p.cfg)
	d.StockExtreme = &stock
	return d
}

// save is called under Panel.mu; no secret is ever returned by this API.
func (p *Panel) save(w http.ResponseWriter, r *http.Request) {
	var d Settings
	if err := decode(w, r, &d); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if d.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	if d.Markets == nil {
		reject(w, 400, "需要关注列表和市场统一策略，请刷新页面后再保存")
		return
	}
	if (d.AlpacaKey != "" || d.AlpacaSecret != "") && ((d.AlpacaKey == "" && effective(p.secrets, p.cfg.Alpaca.KeyEnv) == "") || (d.AlpacaSecret == "" && effective(p.secrets, p.cfg.Alpaca.SecretEnv) == "")) {
		reject(w, 400, "Alpaca API凭据必须成对提供")
		return
	}
	p.saveSettings(w, d)
}

// saveSettings is shared by full settings and isolated watchlist commits.
func (p *Panel) saveSettings(w http.ResponseWriter, d Settings) {
	// Source is deployment-owned, never a browser-controlled setting.
	d.EquitySource = p.cfg.EquitySource
	normalizeSettingsInput(&d)
	base, err := config.Marshal(p.cfg)
	if err != nil {
		reject(w, 500, "当前配置无法读取")
		return
	}
	var raw map[string]any
	if err = yaml.Unmarshal(base, &raw); err != nil {
		reject(w, 500, "配置处理失败")
		return
	}
	raw["poll_interval"] = d.PollInterval
	raw["dry_run"] = d.DryRun
	delete(raw, "rules")
	raw["markets"] = d.Markets
	candidate, err := yaml.Marshal(raw)
	if err != nil {
		reject(w, 400, "配置格式无效")
		return
	}
	cfg, err := config.Parse(candidate)
	if err != nil {
		reject(w, 400, "配置校验失败：请检查窗口、阈值、标的、冷却和采集间隔")
		return
	}
	secrets := cloneSecrets(p.secrets)
	if d.ClearWebhook {
		secrets[cfg.Webhook.URLEnv] = ""
		secrets[cfg.Webhook.HeadersEnv] = ""
	}
	if d.WebhookURL != "" {
		secrets[cfg.Webhook.URLEnv] = d.WebhookURL
	}
	if d.WebhookHeaders != nil {
		b, e := json.Marshal(d.WebhookHeaders)
		if e != nil {
			reject(w, 400, "Webhook 请求头无效")
			return
		}
		secrets[cfg.Webhook.HeadersEnv] = string(b)
	}
	if d.AlpacaKey != "" {
		secrets[cfg.Alpaca.KeyEnv] = d.AlpacaKey
	}
	if d.AlpacaSecret != "" {
		secrets[cfg.Alpaca.SecretEnv] = d.AlpacaSecret
	}
	p.saveCandidate(w, cfg, secrets, "配置已保存并自动加载；正在发送中的请求无法撤回")
}

// saveCandidate validates and atomically commits a complete candidate. Panel.mu must be held.
func (p *Panel) saveCandidate(w http.ResponseWriter, cfg config.Config, secrets map[string]string, message string) {
	if err := validateSecretLengths(cfg, secrets); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if cfg.Alerts != nil {
		used := map[string]bool{}
		for _, rule := range cfg.Rules {
			used[rule.WebhookID] = true
		}
		for _, endpoint := range cfg.Endpoints {
			if err := validateEndpoint(cfg, endpoint, secrets, used[endpoint.ID]); err != nil {
				reject(w, 400, err.Error())
				return
			}
		}
	} else {
		if !cfg.DryRun && len(cfg.Rules) > 0 && effective(secrets, cfg.Webhook.URLEnv) == "" {
			reject(w, 400, "关闭演练前请先配置电话Webhook")
			return
		}
		if rawURL := effective(secrets, cfg.Webhook.URLEnv); rawURL != "" {
			headers := map[string]string{}
			if v := effective(secrets, cfg.Webhook.HeadersEnv); v != "" {
				if json.Unmarshal([]byte(v), &headers) != nil {
					reject(w, 400, "Webhook 请求头必须是 JSON 字符串映射")
					return
				}
			}
			if _, e := webhook.New(rawURL, headers, cfg.Webhook.Timeout, cfg.Webhook.AllowHTTP); e != nil {
				reject(w, 400, "Webhook URL或请求头不安全，需要HTTPS")
				return
			}
		}
	}
	// Raw YAML and secret map live in one atomically replaced private file.
	canonical, err := config.Marshal(cfg)
	if err != nil {
		reject(w, 400, "配置无效")
		return
	}
	state := savedState{Version: 1, Config: string(canonical), Secrets: secrets}
	payload, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		reject(w, 500, "配置保存失败")
		return
	}
	if len(payload) > maxManagedStateBytes {
		reject(w, 400, "序列化配置过大，无法保存；请减少规则或凭据长度")
		return
	}
	err = p.opt.Apply(cfg, secrets, func() error { return atomicWrite(p.opt.StatePath, payload) })
	if err != nil {
		reject(w, 400, "配置未生效：请检查凭据、Webhook和数据目录；原配置继续运行，但部分排队通知可能已取消；正在发送中的请求无法撤回")
		return
	}
	p.cfg = cfg
	p.secrets = secrets
	p.revision = revisionOf(canonical, secrets)
	reply(w, 200, map[string]string{"revision": p.revision, "message": message, "equity_source": cfg.EquitySource})
}
func atomicWrite(path string, data []byte) error {
	return atomicWriteWithDirSync(path, data, (*os.File).Sync)
}

func atomicWriteWithDirSync(path string, data []byte, syncDir func(*os.File) error) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	// Directory access is a precondition, not a fallible step after commit.
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	f, err := os.CreateTemp(filepath.Dir(path), ".panel-state-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer os.Remove(name)
	if err = f.Chmod(0600); err != nil {
		f.Close()
		return err
	}
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(name, path); err != nil {
		return err
	}
	// Rename is the commit point: returning an error now would leave the new
	// snapshot on disk while Apply resumes the old runtime. A failed directory
	// sync affects power-loss durability, not visibility or commit success.
	if err = syncDir(dir); err != nil {
		slog.Warn("panel state committed; directory sync failed, power-loss durability not guaranteed")
	}
	return nil
}

// LoadManaged loads an optional panel snapshot; corrupt state fails closed.
func LoadManaged(path string, fallback config.Config) (config.Config, map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fallback, map[string]string{}, nil
	}
	if err != nil {
		return config.Config{}, nil, err
	}
	if len(data) > maxManagedStateBytes {
		return config.Config{}, nil, errors.New("managed state too large")
	}
	var state savedState
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&state); err != nil || state.Version != 1 {
		return config.Config{}, nil, errors.New("managed state invalid")
	}
	if decoder.Decode(new(any)) != io.EOF {
		return config.Config{}, nil, errors.New("managed state contains trailing JSON")
	}
	cfg, err := config.Parse([]byte(state.Config))
	if err != nil {
		return config.Config{}, nil, errors.New("managed config invalid")
	}
	allowed := map[string]bool{cfg.Webhook.URLEnv: true, cfg.Webhook.HeadersEnv: true, cfg.Alpaca.KeyEnv: true, cfg.Alpaca.SecretEnv: true}
	for _, endpoint := range cfg.Endpoints {
		allowed[endpoint.URLEnv] = true
		allowed[endpoint.HeadersEnv] = true
	}
	for k := range state.Secrets {
		if !allowed[k] {
			return config.Config{}, nil, errors.New("unexpected secret name")
		}
	}
	if err := validateSecretLengths(cfg, state.Secrets); err != nil {
		return config.Config{}, nil, err
	}
	return cfg, cloneSecrets(state.Secrets), nil
}
