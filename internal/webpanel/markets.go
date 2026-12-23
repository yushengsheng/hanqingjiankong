package webpanel

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"marketwatch/internal/provider"
	"marketwatch/internal/refresh"
)

// Both public lists are immutable between refreshes. Retain only the encodings
// actually requested, with a fresh pair on every publication (including stale).
type marketResponse func(http.ResponseWriter, *http.Request)

func cachedMarket(value any) marketResponse {
	plain := sync.OnceValue(func() statusBody { return encodeStatus(value, false) })
	gzip := sync.OnceValue(func() statusBody { return encodeStatus(value, true) })
	return func(w http.ResponseWriter, r *http.Request) {
		if wantsGzip(r) {
			gzip().write(w)
		} else {
			plain().write(w)
		}
	}
}

type marketSnapshot struct {
	Market    string                `json:"market"`
	UpdatedAt time.Time             `json:"updated_at"`
	Items     []provider.SpotTicker `json:"items"`
	Stale     bool                  `json:"stale"`
	reply     marketResponse
}

// Only board refreshes wait for this lock. An immutable published snapshot
// lets history requests check membership without waiting on the exchange.
type marketBoard struct {
	gate       refresh.Gate
	snapshot   atomic.Pointer[marketSnapshot]
	retryAt    time.Time
	history    historyCache
	equityOnce sync.Once
	equity     *provider.BinanceEquity
}

func (b *marketBoard) current() *marketSnapshot {
	s := b.snapshot.Load()
	if s == nil || time.Since(s.UpdatedAt) > 5*time.Minute {
		return nil
	}
	return s
}

func (b *marketBoard) publish(snapshot *marketSnapshot) {
	snapshot.reply = cachedMarket(snapshot)
	b.snapshot.Store(snapshot)
}

func (b *marketBoard) spot(ctx context.Context, base string, timeout time.Duration) *marketSnapshot {
	if b.gate.Acquire(ctx) != nil {
		return b.current()
	}
	defer b.gate.Release()
	if time.Now().Before(b.retryAt) {
		return b.current()
	}
	api := provider.NewBinance(base, &http.Client{Timeout: timeout})
	items, err := api.SpotMarkets(ctx)
	if err == nil {
		b.publish(&marketSnapshot{Market: "binance", UpdatedAt: time.Now().UTC(), Items: items})
		b.retryAt = time.Now().Add(30 * time.Second)
	} else if ctx.Err() == nil {
		if prev := b.current(); prev != nil && !prev.Stale {
			old := *prev
			old.Stale = true
			b.publish(&old)
		}
		b.retryAt = time.Now().Add(10 * time.Second)
	}
	return b.current()
}

func (p *Panel) markets(w http.ResponseWriter, r *http.Request, base string, timeout time.Duration) {
	if r.URL.Query().Get("market") != "binance" {
		reject(w, http.StatusBadRequest, "不支持此行情市场")
		return
	}
	board := p.board.spot(r.Context(), base, timeout)
	if board == nil {
		reject(w, http.StatusServiceUnavailable, "币安行情暂不可用，请稍后重试")
		return
	}
	board.reply(w, r)
}

type marketHistory struct {
	NextWeekBase float64   `json:"next_week_base,omitempty"`
	Basis        string    `json:"basis,omitempty"`
	Venue        string    `json:"venue,omitempty"`
	TradeDate    string    `json:"trade_date,omitempty"`
	Stale        bool      `json:"stale,omitempty"`
	Source       string    `json:"source,omitempty"`
	HourBase     float64   `json:"hour_base,omitempty"`
	DayBase      float64   `json:"day_base,omitempty"`
	WeekBase     float64   `json:"week_base,omitempty"`
	Days         int       `json:"days,omitempty"`
	Symbol       string    `json:"symbol"`
	Prices       []float64 `json:"prices"`
	UpdatedAt    time.Time `json:"updated_at"`
}

type historyEntry struct {
	ready   chan struct{}
	data    marketHistory
	status  int
	expires time.Time
}

type historyCache struct {
	mu               sync.Mutex
	entries          map[string]*historyEntry
	window           time.Time
	requests, active int
}

// Reserve a download only on a cache miss. A nil entry means the new
// request would exceed the concurrency or rate limit.
func (c *historyCache) reserve(key string, now time.Time) (*historyEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if now.Sub(c.window) >= time.Minute {
		c.window, c.requests = now, 0
		for key, entry := range c.entries {
			if !entry.expires.IsZero() && !now.Before(entry.expires) {
				delete(c.entries, key)
			}
		}
	}
	if entry := c.entries[key]; entry != nil && (entry.expires.IsZero() || now.Before(entry.expires)) {
		return entry, false
	}
	if c.active >= 3 || c.requests >= 90 {
		return nil, false
	}
	if c.entries == nil {
		c.entries = make(map[string]*historyEntry)
	}
	entry := &historyEntry{ready: make(chan struct{})}
	c.entries[key] = entry
	c.active++
	c.requests++
	return entry, true
}

func (c *historyCache) get(ctx context.Context, key string, ttl time.Duration, fetch func(time.Time) (marketHistory, error)) (marketHistory, int) {
	var entry *historyEntry
	var now time.Time
	for {
		if ctx.Err() != nil {
			return marketHistory{}, http.StatusServiceUnavailable
		}
		now = time.Now()
		var download bool
		entry, download = c.reserve(key, now)
		if entry == nil {
			return marketHistory{}, http.StatusTooManyRequests
		}
		if download {
			break
		}
		select {
		case <-ctx.Done():
			return marketHistory{}, http.StatusServiceUnavailable
		case <-entry.ready:
			if entry.status != 0 {
				return entry.data, entry.status
			}
			// The original caller left without publishing a result. Remaining
			// viewers compete for one replacement under the same limits.
		}
	}
	data, err := fetch(now)
	if err == nil && data.Basis == "close" && !data.Stale {
		ttl = stockCloseTTL(now, ttl)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	defer close(entry.ready)
	c.active--
	if err != nil {
		if ctx.Err() != nil {
			delete(c.entries, key)
		} else {
			entry.status = http.StatusServiceUnavailable
			entry.expires = time.Now().Add(20 * time.Second)
		}
		return marketHistory{}, http.StatusServiceUnavailable
	}
	entry.data = data
	entry.status = http.StatusOK
	entry.expires = now.Add(ttl)
	return entry.data, entry.status
}

func (p *Panel) marketHistory(w http.ResponseWriter, r *http.Request, base string, timeout time.Duration) {
	board := p.board.current()
	if board == nil {
		reject(w, http.StatusServiceUnavailable, "请先刷新市场行情")
		return
	}
	symbol := r.URL.Query().Get("symbol")
	for _, item := range board.Items {
		if symbol != item.Symbol {
			continue
		}
		p.serveChart(w, r, symbol, 10*time.Minute, func(now time.Time) (marketHistory, error) {
			api := provider.NewBinance(base, &http.Client{Timeout: timeout})
			prices, err := api.SpotHourly(r.Context(), symbol, now)
			return hourlyHistory(symbol, prices, now), err
		})
		return
	}
	reject(w, http.StatusBadRequest, "该标的不在当前现货市场")
}

func hourlyHistory(symbol string, prices []float64, now time.Time) marketHistory {
	return marketHistory{Symbol: symbol, Prices: prices, UpdatedAt: now.UTC().Truncate(time.Hour).Add(-time.Millisecond)}
}

func (p *Panel) serveChart(w http.ResponseWriter, r *http.Request, key string, ttl time.Duration, fetch func(time.Time) (marketHistory, error)) {
	history, status := p.board.history.get(r.Context(), key, ttl, fetch)
	switch status {
	case http.StatusOK:
		replyStatus(w, r, history)
	case http.StatusTooManyRequests:
		reject(w, status, "行情图请求较多，请稍后重试")
	default:
		reject(w, status, "暂无可用的历史行情")
	}
}
