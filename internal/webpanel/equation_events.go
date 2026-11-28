package webpanel

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

func (p *Panel) equationEvents(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		reject(w, http.StatusMethodNotAllowed, "方程式异动仅支持只读查询")
		return
	}
	if len(r.URL.RawQuery) > 2048 {
		reject(w, http.StatusBadRequest, "方程式异动查询参数无效")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		reject(w, http.StatusBadRequest, "方程式异动查询参数无效")
		return
	}
	for key, values := range query {
		if (key != "channel" && key != "before" && key != "limit") || len(values) != 1 || values[0] == "" {
			reject(w, http.StatusBadRequest, "方程式异动查询参数无效")
			return
		}
	}
	channel := query.Get("channel")
	if channel == "" {
		channel = "all"
	}
	if channel != "all" && channel != "pricechange" && channel != "major" && channel != "tfmoves" {
		reject(w, http.StatusBadRequest, "方程式异动频道无效")
		return
	}
	before := query.Get("before")
	if len(before) > 512 {
		reject(w, http.StatusBadRequest, "方程式异动分页参数无效")
		return
	}
	// Opaque cursor: preserve its bytes, but prohibit whitespace/control/non-ASCII.
	for _, c := range before {
		if c < 0x21 || c > 0x7e {
			reject(w, http.StatusBadRequest, "方程式异动分页参数无效")
			return
		}
	}
	limit := 20
	if raw := query.Get("limit"); raw != "" {
		for _, c := range raw {
			if c < '0' || c > '9' {
				reject(w, http.StatusBadRequest, "方程式异动每页数量无效")
				return
			}
		}
		limit, err = strconv.Atoi(raw)
		if err != nil || limit < 1 || limit > 50 {
			reject(w, http.StatusBadRequest, "方程式异动每页数量须为1至50")
			return
		}
	}
	if p.opt.EquationEvents == nil {
		reject(w, http.StatusServiceUnavailable, "方程式异动暂不可用，请稍后重试")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	data, err := p.opt.EquationEvents(ctx, channel, before, limit)
	if err != nil {
		reject(w, http.StatusServiceUnavailable, "方程式异动读取失败，请稍后重试")
		return
	}
	reply(w, http.StatusOK, data)
}
