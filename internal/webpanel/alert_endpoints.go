package webpanel

import (
	"net/http"
	"slices"

	"marketwatch/internal/config"
)

func (p *Panel) saveSymbolAlerts(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SymbolAlertForm
		Revision       string             `json:"revision"`
		AddToWatchlist bool               `json:"add_to_watchlist"`
		SaveTemplate   *AlertTemplateForm `json:"save_template"`
	}
	if err := decodeStrict(w, r, &body); err != nil {
		reject(w, 400, err.Error())
		return
	}
	p.saveAlertChanges(w, body.Revision, []SymbolAlertForm{body.SymbolAlertForm}, body.AddToWatchlist, body.SaveTemplate)
}

func (p *Panel) saveAlertBatch(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision       string            `json:"revision"`
		Alerts         []SymbolAlertForm `json:"alerts"`
		AddToWatchlist bool              `json:"add_to_watchlist"`
	}
	if err := decodeStrict(w, r, &body); err != nil {
		reject(w, 400, err.Error())
		return
	}
	p.saveAlertChanges(w, body.Revision, body.Alerts, body.AddToWatchlist, nil)
}

// Under Panel.mu each entry replaces just its instrument's conditions. A single
// candidate commits all changes, including optional watch entries and template.
func (p *Panel) saveAlertChanges(w http.ResponseWriter, revision string, changes []SymbolAlertForm, add bool, template *AlertTemplateForm) {
	if revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	if len(changes) == 0 || len(changes) > 200 {
		reject(w, 400, "请提交 1 至 200 个标的")
		return
	}
	cfg := p.cfg
	seen := make(map[string]bool, len(changes))
	markets := *cfg.Markets
	markets.Binance.Symbols = slices.Clip(markets.Binance.Symbols)
	markets.Alpaca.Symbols = slices.Clip(markets.Alpaca.Symbols)
	cfg.Markets = &markets
	for i := range changes {
		a := &changes[i]
		if a.Strategies == nil || len(a.Strategies) > config.MaxConditionsPerSet || (a.Market != "binance" && a.Market != "alpaca") {
			reject(w, 400, "需要有效市场和策略列表，每标的最多10条")
			return
		}
		group := &cfg.Markets.Binance
		if a.Market == "alpaca" {
			group = &cfg.Markets.Alpaca
		}
		a.Symbol = p.inputSymbol(a.Symbol, a.Market)
		if a.Symbol == "" || seen[a.Market+"/"+a.Symbol] {
			reject(w, 400, "标的代码为空或重复")
			return
		}
		seen[a.Market+"/"+a.Symbol] = true
		if !slices.Contains(group.Symbols, a.Symbol) {
			if !add || len(a.Strategies) == 0 {
				reject(w, 400, "请先把标的加入对应市场关注列表")
				return
			}
			if len(group.Symbols) >= config.MaxSymbolsPerMarket {
				reject(w, 400, "当前市场最多关注100个标的")
				return
			}
			group.Symbols = append(group.Symbols, a.Symbol)
		}
	}
	const invalid = "警报配置无效，请检查策略参数、模板和通知渠道"
	// Keep untouched conditions in their native representation and original
	// order. Replacements are appended in request order, empty sets delete.
	cfg.Alerts = make([]config.SymbolAlert, 0, len(p.cfg.Alerts)+len(changes))
	for _, a := range p.cfg.Alerts {
		if !seen[a.Market+"/"+a.Symbol] {
			cfg.Alerts = append(cfg.Alerts, a)
		}
	}
	for _, a := range changes {
		if len(a.Strategies) == 0 {
			continue
		}
		conditions, err := parseConditions(a.Strategies)
		if err != nil {
			reject(w, 400, invalid)
			return
		}
		cfg.Alerts = append(cfg.Alerts, config.SymbolAlert{Market: a.Market, Symbol: a.Symbol, Strategies: conditions})
	}
	if template != nil {
		if len(changes[0].Strategies) == 0 || len(template.Strategies) == 0 {
			reject(w, 400, "同时保存模板需要至少一个警报条件")
			return
		}
		saved, err := template.parse()
		if err != nil {
			reject(w, 400, invalid)
			return
		}
		cfg.Templates = append(slices.Clip(cfg.Templates), saved)
	}
	p.saveCandidate(w, cfg, cloneSecrets(p.secrets), invalid, "逐标的警报已保存并自动加载")
}

func (p *Panel) saveAlertTemplates(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision  string               `json:"revision"`
		Templates *[]AlertTemplateForm `json:"templates"`
	}
	if err := decodeStrict(w, r, &body); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if body.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	if body.Templates == nil || len(*body.Templates) > config.MaxTemplates {
		reject(w, 400, "模板列表无效，最多30个模板")
		return
	}
	cfg := p.cfg
	const invalid = "模板配置无效，请检查名称、条件和通知渠道"
	cfg.Templates = nil
	for _, form := range *body.Templates {
		t, err := form.parse()
		if err != nil {
			reject(w, 400, invalid)
			return
		}
		cfg.Templates = append(cfg.Templates, t)
	}
	p.saveCandidate(w, cfg, cloneSecrets(p.secrets), invalid, "警报模板已保存")
}
