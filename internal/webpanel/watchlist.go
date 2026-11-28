package webpanel

import (
	"marketwatch/internal/config"
	"net/http"
)

// saveWatchlist merges only selected symbols into the persisted settings, never
// the browser's possibly incomplete notification or strategy drafts.
func (p *Panel) saveWatchlist(w http.ResponseWriter, r *http.Request) {
	var d struct {
		Revision string   `json:"revision"`
		Market   string   `json:"market"`
		Symbols  []string `json:"symbols"`
	}
	if err := decode(w, r, &d); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if d.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	if (d.Market != "binance" && d.Market != "alpaca") || d.Symbols == nil || len(d.Symbols) > 100 {
		reject(w, 400, "需要有效市场和最多100个标的的数组")
		return
	}
	current := p.publicSettings()
	if current.Markets == nil {
		reject(w, 422, "当前配置无法迁移，请联系管理员")
		return
	}
	if d.Market == "binance" {
		current.Markets.Binance.Symbols = d.Symbols
	} else {
		current.Markets.Alpaca.Symbols = d.Symbols
	}
	if p.cfg.Alerts != nil {
		normalizeSettingsInput(&current)
		base := p.cfg
		group := *base.Markets
		group.Binance = config.MarketGroup{Symbols: append([]string{}, group.Binance.Symbols...), Strategies: append([]config.Strategy{}, group.Binance.Strategies...)}
		group.Alpaca = config.MarketGroup{Symbols: append([]string{}, group.Alpaca.Symbols...), Strategies: append([]config.Strategy{}, group.Alpaca.Strategies...)}
		selected := current.Markets.Binance.Symbols
		if d.Market == "binance" {
			group.Binance.Symbols = selected
		} else {
			selected = current.Markets.Alpaca.Symbols
			group.Alpaca.Symbols = selected
		}
		kept := make(map[string]bool, len(selected))
		for _, symbol := range selected {
			kept[symbol] = true
		}
		alerts := make([]config.SymbolAlert, 0, len(*base.Alerts))
		for _, alert := range *base.Alerts {
			if alert.Market != d.Market || kept[alert.Symbol] {
				alerts = append(alerts, alert)
			}
		}
		base.Markets = &group
		candidate, err := config.WithAlerts(base, alerts, base.Endpoints)
		if err != nil {
			reject(w, 400, "关注列表无效，请检查代码、数量和现有警报")
			return
		}
		p.saveCandidate(w, candidate, cloneSecrets(p.secrets), "关注列表已保存")
		return
	}
	p.saveSettings(w, current)
}
