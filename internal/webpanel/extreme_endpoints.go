package webpanel

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"unicode/utf8"

	"marketwatch/internal/config"
)

func (p *Panel) stockExtremeSymbols(w http.ResponseWriter, r *http.Request) {
	readExtremeSymbols(w, r, "股票", p.opt.StockSymbols)
}

func readExtremeSymbols(w http.ResponseWriter, r *http.Request, market string, list func(string, int, int) any) {
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(q.Get("q")) > 128 || !utf8.ValidString(q.Get("q")) {
		reject(w, 400, market+"筛选格式无效")
		return
	}
	for k, values := range q {
		if len(values) != 1 || (k != "q" && k != "offset" && k != "limit") {
			reject(w, 400, market+"筛选格式无效")
			return
		}
	}
	read := func(name string, fallback int) int {
		if !q.Has(name) {
			return fallback
		}
		n, err := strconv.Atoi(q.Get(name))
		if err != nil {
			return -1
		}
		return n
	}
	offset, limit := read("offset", 0), read("limit", 50)
	if offset < 0 || offset > 100000 || limit < 1 || limit > 200 {
		reject(w, 400, market+"分页范围无效")
		return
	}
	if list == nil {
		reply(w, 200, map[string]any{"total": 0, "items": []any{}})
		return
	}
	reply(w, 200, list(q.Get("q"), offset, limit))
}

type ExtremeSettingsForm struct {
	Market       string  `json:"market"`
	Section      string  `json:"section"`
	Revision     string  `json:"revision"`
	Enabled      *bool   `json:"enabled"`
	NotifyWechat *bool   `json:"notify_wechat"`
	Threshold5m  float64 `json:"threshold_5m"`
	Threshold1h  float64 `json:"threshold_1h"`
	Threshold4h  float64 `json:"threshold_4h"`
	Threshold24h float64 `json:"threshold_24h"`
	WebhookID    string  `json:"webhook_id"`
}

func (p *Panel) saveExtremeSettings(w http.ResponseWriter, r *http.Request) {
	var input map[string]json.RawMessage
	if err := decodeAlertInput(w, r, &input); err != nil {
		reject(w, 400, err.Error())
		return
	}
	var body ExtremeSettingsForm
	encoded, _ := json.Marshal(input)
	if err := json.Unmarshal(encoded, &body); err != nil {
		reject(w, 400, "极端监控设置格式无效")
		return
	}
	allowed := map[string]bool{"revision": true}
	if body.Market == "" && body.Section == "" {
		// Older clients can still save the existing crypto policy atomically.
		allowed["enabled"], allowed["notify_wechat"], allowed["webhook_id"] = true, true, true
	} else if (body.Market != "binance" && body.Market != "binance_stocks") || (body.Section != "notifications" && body.Section != "thresholds") {
		reject(w, 400, "请选择有效的市场与设置板块")
		return
	} else {
		allowed["market"], allowed["section"] = true, true
		if body.Section == "notifications" {
			if body.NotifyWechat == nil {
				reject(w, 400, "需提供 Telegram 通知开关")
				return
			}
			allowed["notify_wechat"] = true
		}
	}
	if body.Section != "notifications" {
		for _, key := range []string{"threshold_5m", "threshold_1h", "threshold_4h", "threshold_24h"} {
			allowed[key] = true
		}
	}
	for key := range input {
		if !allowed[key] {
			reject(w, 400, "请求包含其他板块或不支持的字段")
			return
		}
	}
	if body.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	ext := config.DefaultExtremeConfig()
	if p.cfg.Extreme != nil {
		ext = *p.cfg.Extreme
	}
	if body.Market == "binance_stocks" {
		ext = config.StockExtremeConfig(p.cfg)
	}
	if body.Enabled != nil {
		ext.Enabled = *body.Enabled
	}
	if body.NotifyWechat != nil {
		ext.NotifyWechat = *body.NotifyWechat
	}
	if body.Section != "notifications" {
		ext.Threshold5m = body.Threshold5m
		ext.Threshold1h = body.Threshold1h
		ext.Threshold4h = body.Threshold4h
		ext.Threshold24h = body.Threshold24h
	}
	// Preserve legacy metadata on a section-only edit. Only the legacy full
	// save normalizes this field. Extreme alerts never route to Webhook.
	if body.Section == "" {
		ext.WebhookID = ""
	}
	if err := ext.Validate(); err != nil {
		reject(w, 400, err.Error())
		return
	}
	candidate := p.cfg
	if body.Market == "binance_stocks" {
		candidate.StockExtreme = &ext
	} else {
		candidate.Extreme = &ext
	}
	p.saveCandidate(w, candidate, cloneSecrets(p.secrets), "极端监控设置已保存")
}
