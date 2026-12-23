package webpanel

import (
	"net/http"

	"marketwatch/internal/config"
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
	if (d.Market != "binance" && d.Market != "alpaca") || d.Symbols == nil || len(d.Symbols) > config.MaxSymbolsPerMarket {
		reject(w, 400, "需要有效市场和最多100个标的的数组")
		return
	}
	base := p.cfg
	group := *base.Markets
	selected := p.inputSymbols(d.Symbols, d.Market)
	if d.Market == "binance" {
		group.Binance.Symbols = selected
	} else {
		group.Alpaca.Symbols = selected
	}
	kept := make(map[string]bool, len(selected))
	for _, symbol := range selected {
		kept[symbol] = true
	}
	alerts := make([]config.SymbolAlert, 0, len(base.Alerts))
	for _, alert := range base.Alerts {
		if alert.Market != d.Market || kept[alert.Symbol] {
			alerts = append(alerts, alert)
		}
	}
	base.Markets, base.Alerts = &group, alerts
	p.saveCandidate(w, base, cloneSecrets(p.secrets), "关注列表无效，请检查代码、数量和现有警报", "关注列表已保存")
}
