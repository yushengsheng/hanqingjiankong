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

	"marketwatch/internal/config"
	"marketwatch/internal/telegram"
)

const (
	maxManagedStateBytes  = 256 << 10
	maxWebhookURLBytes    = 8192
	maxWebhookHeaderBytes = 16 << 10
)

type MarketForm struct {
	Symbols []string `json:"symbols"`
}
type MarketsForm struct {
	Binance MarketForm `json:"binance"`
	Alpaca  MarketForm `json:"alpaca"`
}
type Settings struct {
	EquitySource     string              `json:"equity_source"`
	Revision         string              `json:"revision"`
	PollInterval     string              `json:"poll_interval"`
	DryRun           bool                `json:"dry_run"`
	Markets          *MarketsForm        `json:"markets"`
	Alerts           []SymbolAlertForm   `json:"alerts"`
	Webhooks         []WebhookForm       `json:"webhooks"`
	DefaultWebhookID string              `json:"default_webhook_id"`
	Telegram         telegramSummary     `json:"telegram"`
	Templates        []AlertTemplateForm `json:"templates"`
	ExternalLinks    *externalLinks      `json:"external_links"`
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
	for _, endpoint := range cfg.Endpoints {
		if len(secrets[endpoint.URLEnv]) > maxWebhookURLBytes || len(secrets[endpoint.HeadersEnv]) > maxWebhookHeaderBytes {
			return errors.New("通知地址或请求头过长")
		}
	}
	return nil
}
func (p *Panel) publicSettings() Settings {
	cfg := p.cfg
	tg := telegram.FromSecrets(p.secrets)
	return Settings{
		EquitySource: cfg.EquitySource, Revision: p.revision,
		Alerts: p.symbolAlertsForm(), Webhooks: p.webhooksForm(), Templates: p.templatesForm(),
		PollInterval: cfg.PollInterval.String(), DryRun: cfg.DryRun, DefaultWebhookID: cfg.DefaultWebhookID,
		Telegram: telegramSummary{Configured: tg.Configured(), Enabled: tg.Enabled, SyncAll: tg.SyncAll},
		Markets: &MarketsForm{
			Binance: MarketForm{Symbols: append([]string{}, cfg.Markets.Binance.Symbols...)},
			Alpaca:  MarketForm{Symbols: append([]string{}, cfg.Markets.Alpaca.Symbols...)},
		},
	}
}

// save is called under Panel.mu; no secret is ever returned by this API.
func (p *Panel) save(w http.ResponseWriter, r *http.Request) {
	d := Settings{DryRun: p.cfg.DryRun, DefaultWebhookID: p.cfg.DefaultWebhookID}
	if err := decode(w, r, &d); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if d.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	if d.Markets == nil || d.Markets.Binance.Symbols == nil || d.Markets.Alpaca.Symbols == nil {
		reject(w, 400, "请提交两个市场的自选列表")
		return
	}
	// Only the monitoring fields belong to this form. In particular, callers
	// cannot overwrite independent channel, template or alert edits.
	cfg := p.cfg
	interval, err := config.ParseDuration(normalizeDurationInput(d.PollInterval))
	const invalid = "配置校验失败：请检查窗口、阈值、标的、冷却和采集间隔"
	if err != nil {
		reject(w, 400, invalid)
		return
	}
	cfg.PollInterval, cfg.DryRun, cfg.DefaultWebhookID = interval, d.DryRun, d.DefaultWebhookID
	cfg.Markets = &config.MarketsConfig{
		Binance: config.MarketGroup{Symbols: p.inputSymbols(d.Markets.Binance.Symbols, "binance")},
		Alpaca:  config.MarketGroup{Symbols: p.inputSymbols(d.Markets.Alpaca.Symbols, "alpaca")},
	}
	p.saveCandidate(w, cfg, cloneSecrets(p.secrets), invalid, "配置已保存并自动加载；正在发送中的请求无法撤回")
}

// saveCandidate validates and atomically commits a complete candidate. Panel.mu must be held.
func (p *Panel) saveCandidate(w http.ResponseWriter, cfg config.Config, secrets map[string]string, invalid, message string) {
	cfg, canonical, err := config.PrepareSnapshot(cfg)
	if err != nil {
		reject(w, 400, invalid)
		return
	}
	if err := validateSecretLengths(cfg, secrets); err != nil {
		reject(w, 400, err.Error())
		return
	}
	used := map[string]bool{cfg.DefaultWebhookID: true}
	for _, rule := range cfg.Rules {
		used[rule.WebhookID] = true
	}
	for _, endpoint := range cfg.Endpoints {
		if err := validateEndpoint(cfg, endpoint, secrets, used[endpoint.ID]); err != nil {
			reject(w, 400, err.Error())
			return
		}
	}
	// Raw YAML and secret map live in one atomically replaced private file.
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

// Bound the read itself, including a file growing during the read. The
// settings and links stores use the same limit on both reads and writes.
func readManagedFile(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxManagedStateBytes+1))
	if len(data) > maxManagedStateBytes {
		return nil, errors.New("managed state too large")
	}
	return data, err
}

// LoadManaged loads an optional panel snapshot; corrupt state fails closed.
func LoadManaged(path string, initial config.Config) (config.Config, map[string]string, error) {
	data, err := readManagedFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return initial, map[string]string{}, nil
	}
	if err != nil {
		return config.Config{}, nil, err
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
	allowed := map[string]bool{}
	for _, endpoint := range cfg.Endpoints {
		allowed[endpoint.URLEnv] = true
		allowed[endpoint.HeadersEnv] = true
	}
	for k := range state.Secrets {
		if !allowed[k] && !telegram.IsSecretKey(k) {
			return config.Config{}, nil, errors.New("unexpected secret name")
		}
	}
	if err := telegram.FromSecrets(state.Secrets).Validate(); err != nil {
		return config.Config{}, nil, errors.New("invalid Telegram configuration")
	}
	if err := validateSecretLengths(cfg, state.Secrets); err != nil {
		return config.Config{}, nil, err
	}
	return cfg, cloneSecrets(state.Secrets), nil
}
