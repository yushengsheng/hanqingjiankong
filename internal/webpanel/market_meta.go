package webpanel

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"marketwatch/internal/refresh"
)

// Binance's public website catalog is optional display data. No names or
// supply values participate in price collection or alert evaluation.
const marketMetaURL = "https://www.binance.com/bapi/asset/v2/public/asset-service/product/get-products?includeEtf=true"
const marketMetaLimit = 3 << 20

type marketMetaItem struct {
	Symbol string  `json:"symbol"`
	Name   string  `json:"name,omitempty"`
	Supply float64 `json:"supply,omitempty"`
}

type marketMetaSnapshot struct {
	UpdatedAt time.Time        `json:"updated_at"`
	Items     []marketMetaItem `json:"items"`
	Stale     bool             `json:"stale"`
	reply     marketResponse
}

type marketMetaCache struct {
	gate    refresh.Gate
	data    marketMetaSnapshot
	retryAt time.Time
}

func fetchMarketMeta(ctx context.Context, client *http.Client) ([]marketMetaItem, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, marketMetaURL, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, errors.New("catalog unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, marketMetaLimit+1))
	if err != nil || len(body) > marketMetaLimit {
		return nil, errors.New("invalid catalog size")
	}
	var catalog struct {
		Success bool `json:"success"`
		Data    []struct {
			Symbol string          `json:"s"`
			Base   string          `json:"b"`
			Quote  string          `json:"q"`
			Status string          `json:"st"`
			Name   string          `json:"an"`
			Supply json.RawMessage `json:"cs"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &catalog) != nil || !catalog.Success {
		return nil, errors.New("invalid catalog")
	}
	seen := make(map[string]bool)
	var items []marketMetaItem
	for _, row := range catalog.Data {
		if row.Status != "TRADING" || row.Quote != "USDT" || row.Base == "" || row.Symbol != row.Base+"USDT" || len(row.Symbol) > 128 || seen[row.Symbol] {
			continue
		}
		item := marketMetaItem{Symbol: row.Symbol}
		if name := strings.TrimSpace(row.Name); !strings.EqualFold(name, row.Base) && len(name) <= 256 {
			item.Name = name
		}
		var cs json.Number
		if json.Unmarshal(row.Supply, &cs) == nil {
			if value, err := cs.Float64(); err == nil && value > 0 {
				item.Supply = value
			}
		}
		if item.Name != "" || item.Supply > 0 {
			seen[row.Symbol] = true
			items = append(items, item)
		}
	}
	if len(items) == 0 {
		return nil, errors.New("empty catalog")
	}
	return items, nil
}

func (c *marketMetaCache) get(ctx context.Context, client *http.Client) marketMetaSnapshot {
	if c.gate.Acquire(ctx) != nil {
		return marketMetaSnapshot{}
	}
	defer c.gate.Release()
	if !time.Now().Before(c.retryAt) {
		items, err := fetchMarketMeta(ctx, client)
		if err == nil {
			c.data = marketMetaSnapshot{UpdatedAt: time.Now().UTC(), Items: items}
			c.retryAt = c.data.UpdatedAt.Add(30 * time.Minute)
		} else if ctx.Err() == nil {
			if !c.data.Stale {
				c.data.Stale = true
				c.data.reply = nil
			}
			c.retryAt = time.Now().Add(time.Minute)
		}
	}
	if time.Since(c.data.UpdatedAt) > 6*time.Hour {
		return marketMetaSnapshot{}
	}
	if c.data.reply == nil {
		c.data.reply = cachedMarket(c.data)
	}
	return c.data
}

func (p *Panel) marketMeta(w http.ResponseWriter, r *http.Request, base string, timeout time.Duration) {
	if strings.TrimRight(base, "/") != "https://api.binance.com" {
		reject(w, http.StatusServiceUnavailable, "当前行情源不提供币种资料")
		return
	}
	if timeout <= 0 || timeout > 8*time.Second {
		timeout = 8 * time.Second
	}
	data := p.meta.get(r.Context(), &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	})
	if len(data.Items) == 0 {
		reject(w, http.StatusServiceUnavailable, "币种资料暂不可用")
		return
	}
	data.reply(w, r)
}
