package extreme

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"marketwatch/internal/model"
)

type EventRecorder interface {
	RecordEvent(ctx context.Context, e model.Event) error
}

type PricePoint struct {
	Time   int64   `json:"t"`            // unix seconds (legacy compatibility)
	Millis int64   `json:"tm,omitempty"` // exact source timestamp
	Price  float64 `json:"p"`
}

type CoinData struct {
	Symbol      string
	Market      string // "binance" (现货) or "binance_futures" (合约)
	Price       float64
	Open24h     float64
	Volume24h   float64 // USDT 24h volume
	QuoteTime   time.Time
	EventTime   time.Time
	LastReceive time.Time
	Eligible    bool
	OpenTime    time.Time
	CloseTime   time.Time
	History     []PricePoint

	Has5m    bool
	Change5m float64
	Anchor5m float64
	Time5m   time.Time

	Has1h    bool
	Change1h float64
	Anchor1h float64
	Time1h   time.Time

	Has4h    bool
	Change4h float64
	Anchor4h float64
	Time4h   time.Time

	Has24h    bool
	Change24h float64
	Anchor24h float64
	Time24h   time.Time
}

type RankItem struct {
	Symbol    string  `json:"symbol"`
	Market    string  `json:"market"` // "binance" or "binance_futures"
	Price     float64 `json:"price"`
	Change    float64 `json:"change"` // change for the active window
	Change5m  float64 `json:"change_5m"`
	Has5m     bool    `json:"has_5m"`
	Change1h  float64 `json:"change_1h"`
	Has1h     bool    `json:"has_1h"`
	Change4h  float64 `json:"change_4h"`
	Has4h     bool    `json:"has_4h"`
	Change24h float64 `json:"change_24h"`
	Has24h    bool    `json:"has_24h"`
	Volume24h float64 `json:"volume_24h"`
	QuoteTime string  `json:"quote_time"`
}

type StatusView struct {
	SpotConnected      bool                  `json:"spot_connected"`
	FuturesConnected   bool                  `json:"futures_connected"`
	LastReceive        string                `json:"last_receive"`
	SpotLastReceive    string                `json:"spot_last_receive"`
	FuturesLastReceive string                `json:"futures_last_receive"`
	StaleCount         int                   `json:"stale_count"`
	Scope              string                `json:"scope"`
	Window24hSource    string                `json:"window_24h_source"`
	Enabled            bool                  `json:"enabled"`
	NotifyWechat       bool                  `json:"notify_wechat"`
	LastUpdated        string                `json:"last_updated"`
	SpotCount          int                   `json:"spot_count"`
	FuturesCount       int                   `json:"futures_count"`
	Config             Config                `json:"config"`
	Gainers            map[string][]RankItem `json:"gainers"` // "5m", "1h", "4h", "24h"
	Losers             map[string][]RankItem `json:"losers"`  // "5m", "1h", "4h", "24h"
	SpotGainers        map[string][]RankItem `json:"spot_gainers"`
	SpotLosers         map[string][]RankItem `json:"spot_losers"`
	FuturesGainers     map[string][]RankItem `json:"futures_gainers"`
	FuturesLosers      map[string][]RankItem `json:"futures_losers"`
}

type Scanner struct {
	cfg                    Config
	recorder               EventRecorder
	logger                 *slog.Logger
	spotURL                string
	futuresURL             string
	streamIdleTimeout      time.Duration
	streamPingInterval     time.Duration
	streamHandshakeTimeout time.Duration
	spotDirectory          *SpotDirectory // attached before Run

	mu                 sync.RWMutex
	coins              map[string]*CoinData // key: market + ":" + symbol
	reservations       map[string]string
	lastAlerts         map[string]time.Time // key: symbol + ":" + window (shared across markets)
	gainers            map[string][]RankItem
	losers             map[string][]RankItem
	marketBoards       [2]rankBoards // spot, futures
	lastUpdate         time.Time
	spotLastReceive    time.Time
	futuresLastReceive time.Time

	spotConnected    bool
	futuresConnected bool
}

func NewScanner(cfg Config, recorder EventRecorder, logger *slog.Logger) *Scanner {
	if logger == nil {
		logger = slog.Default()
	}
	return &Scanner{
		cfg:          cfg,
		recorder:     recorder,
		logger:       logger,
		spotURL:      "wss://stream.binance.com:9443/ws/!ticker_1d@arr",
		futuresURL:   "wss://fstream.binance.com/market/ws/!ticker@arr",
		coins:        make(map[string]*CoinData),
		lastAlerts:   make(map[string]time.Time),
		reservations: make(map[string]string),
		gainers:      make(map[string][]RankItem),
		losers:       make(map[string][]RankItem),
	}
}

func (s *Scanner) SetURLs(spot, futures string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if spot != "" {
		s.spotURL = spot
	}
	if futures != "" {
		s.futuresURL = futures
	}
}

func (s *Scanner) UpdateConfig(cfg Config) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
}

func parseWindowName(w string) string {
	d, err := time.ParseDuration(w)
	if err != nil {
		return ""
	}
	switch d {
	case 5 * time.Minute:
		return "5m"
	case time.Hour:
		return "1h"
	case 4 * time.Hour:
		return "4h"
	case 24 * time.Hour:
		return "24h"
	}
	return ""
}

// RestoreCooldowns merges only valid recent live events. Test/dry events are
// excluded by this layer and by the caller's live-only database query.
func (s *Scanner) RestoreCooldowns(events []model.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.restoreCooldownsLocked(events, time.Now())
}

func (s *Scanner) restoreCooldownsLocked(events []model.Event, now time.Time) {
	for _, e := range events {
		w := parseWindowName(e.Window)
		if e.Test || w == "" || !validSymbol(e.Symbol) || e.CreatedAt.IsZero() || e.CreatedAt.After(now) || now.Sub(e.CreatedAt) >= s.cfg.Cooldown {
			continue
		}
		if e.RuleID != "extreme-binance-"+e.Symbol+"-"+w && e.RuleID != "extreme-binance_futures-"+e.Symbol+"-"+w {
			continue
		}
		key := e.Symbol + ":" + w
		if prev, ok := s.lastAlerts[key]; !ok || e.CreatedAt.After(prev) {
			s.lastAlerts[key] = e.CreatedAt
		}
	}
}

func (s *Scanner) GetConfig() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

func (s *Scanner) Run(ctx context.Context) error {
	cfg := s.GetConfig()
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("invalid extreme config: %w", err)
	}
	var wg sync.WaitGroup

	// 1. Spot Stream
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.runStream(ctx, "spot", s.getSpotURL(), s.handleSpotMessage)
	}()

	// 2. Futures Stream
	wg.Add(1)
	go func() {
		defer wg.Done()
		s.runStream(ctx, "futures", s.getFuturesURL(), s.handleFuturesMessage)
	}()

	// 3. Periodic Sampler and Evaluator (every 5 seconds)
	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				s.sampleAndEvaluate(ctx, now)
			}
		}
	}()

	wg.Wait()
	return nil
}

func (s *Scanner) getSpotURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.spotURL
}

func (s *Scanner) getFuturesURL() string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.futuresURL
}

// Both feeds use the full ticker schema; explicit case-distinct tags prevent
// encoding/json from confusing e/E, o/O and c/C.
type rawTickerItem struct {
	Event       string `json:"e"`
	EventTime   int64  `json:"E"`
	Symbol      string `json:"s"`
	Close       string `json:"c"`
	CloseTime   int64  `json:"C"`
	Open        string `json:"o"`
	OpenTime    int64  `json:"O"`
	QuoteVolume string `json:"q"`
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func validSymbol(symbol string) bool {
	if len(symbol) <= 4 || len(symbol) > 40 || !strings.HasSuffix(symbol, "USDT") {
		return false
	}
	for _, c := range symbol {
		if !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// SetSpotDirectory attaches the display-only directory before starting a scanner.
func (s *Scanner) SetSpotDirectory(d *SpotDirectory) { s.spotDirectory = d }

func (s *Scanner) handleSpotMessage(data []byte) error { return s.handleTickerMessage(data, "binance") }
func (s *Scanner) handleFuturesMessage(data []byte) error {
	return s.handleTickerMessage(data, "binance_futures")
}

func (s *Scanner) handleTickerMessage(data []byte, market string) error {
	var items []rawTickerItem
	if err := json.Unmarshal(data, &items); err != nil {
		return err
	}
	now := time.Now()
	if market == "binance" && s.spotDirectory != nil {
		s.spotDirectory.ingest(items, now)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, it := range items {
		// Spot !ticker@arr was retired; supported !ticker_1d@arr supplies real
		// minute-aligned O/C (effective window can exceed 24h by <60 seconds).
		validEvent := it.Event == "24hrTicker" || market == "binance" && it.Event == "1dTicker"
		if !validSymbol(it.Symbol) || !validEvent {
			continue
		}
		price, e1 := strconv.ParseFloat(it.Close, 64)
		open, e2 := strconv.ParseFloat(it.Open, 64)
		vol, e3 := strconv.ParseFloat(it.QuoteVolume, 64)
		if e1 != nil || e2 != nil || e3 != nil || !finite(price) || !finite(open) || !finite(vol) || price <= 0 || open <= 0 || vol < 0 {
			continue
		}
		if it.EventTime <= 0 || it.CloseTime <= 0 {
			continue
		}
		eventTime := time.UnixMilli(it.EventTime)
		if eventTime.After(now.Add(5 * time.Second)) {
			continue
		}
		quoteTime := time.UnixMilli(it.CloseTime)
		if quoteTime.After(now.Add(5*time.Second)) || quoteTime.After(eventTime.Add(5*time.Second)) {
			continue
		}
		key := market + ":" + it.Symbol
		coin := s.coins[key]
		if coin != nil && (!eventTime.After(coin.EventTime) || !quoteTime.After(coin.QuoteTime)) {
			continue
		}
		if coin == nil {
			if len(s.coins) >= maxCoins {
				continue
			}
			coin = &CoinData{Symbol: it.Symbol, Market: market}
			s.coins[key] = coin
		}
		coin.LastReceive = now
		coin.Eligible = (market == "binance" && s.spotConnected) || (market == "binance_futures" && s.futuresConnected)
		if market == "binance" {
			s.spotLastReceive = now
		} else {
			s.futuresLastReceive = now
		}
		s.lastUpdate = now
		coin.Price, coin.Open24h, coin.Volume24h = price, open, vol
		coin.QuoteTime, coin.EventTime = quoteTime, eventTime
		coin.OpenTime, coin.CloseTime = time.Time{}, time.Time{}
		maxSpan := (24 * time.Hour).Milliseconds()
		if market == "binance" {
			maxSpan += time.Minute.Milliseconds()
		}
		if it.OpenTime > 0 && it.CloseTime > it.OpenTime && it.CloseTime-it.OpenTime <= maxSpan {
			coin.OpenTime, coin.CloseTime = time.UnixMilli(it.OpenTime), time.UnixMilli(it.CloseTime)
		}
	}
	return nil
}

func pointMillis(p PricePoint) int64 {
	if p.Millis != 0 {
		return p.Millis
	}
	return p.Time * 1000
}
func findAnchor(history []PricePoint, targetTime, tolerance int64) (PricePoint, bool) {
	return findAnchorMillis(history, targetTime*1000, tolerance*1000)
}
func findAnchorMillis(history []PricePoint, targetTime, tolerance int64) (PricePoint, bool) {
	idx := sort.Search(len(history), func(i int) bool { return pointMillis(history[i]) > targetTime }) - 1
	if idx >= 0 && targetTime-pointMillis(history[idx]) <= tolerance && finite(history[idx].Price) && history[idx].Price > 0 {
		return history[idx], true
	}
	return PricePoint{}, false
}

func (s *Scanner) sampleAndEvaluate(ctx context.Context, now time.Time) {
	nowUnix := now.Unix()
	cutoff := nowUnix - historyRetentionSeconds

	s.mu.Lock()
	cfg := s.cfg
	alertsToTrigger := make([]model.Event, 0)

	type windowDef struct {
		name      string
		windowStr string
		threshold float64
	}
	windows := []windowDef{
		{"5m", "5m0s", cfg.Threshold5m},
		{"1h", "1h0m0s", cfg.Threshold1h},
		{"4h", "4h0m0s", cfg.Threshold4h},
		{"24h", "24h0m0s", cfg.Threshold24h},
	}

	for key, last := range s.lastAlerts {
		if now.Sub(last) >= cfg.Cooldown {
			delete(s.lastAlerts, key)
		}
	}
	for key, coin := range s.coins {
		coin.History = pruneHistory(coin.History, cutoff)
		if now.Sub(coin.QuoteTime) > 24*time.Hour && now.Sub(coin.LastReceive) > 24*time.Hour {
			delete(s.coins, key)
			continue
		}
		if !s.freshCoin(coin, now) {
			coin.Has5m, coin.Has1h, coin.Has4h, coin.Has24h = false, false, false, false
			continue
		}

		quoteUnix := coin.QuoteTime.Unix()
		quoteMillis := coin.QuoteTime.UnixMilli()
		// Append price point
		hLen := len(coin.History)
		if hLen == 0 || quoteMillis-pointMillis(coin.History[hLen-1]) >= 5000 {
			if cap(coin.History) != maxHistoryPoints {
				bounded := make([]PricePoint, len(coin.History), maxHistoryPoints)
				copy(bounded, coin.History)
				coin.History = bounded
			}
			if len(coin.History) == maxHistoryPoints {
				copy(coin.History, coin.History[1:])
				coin.History = coin.History[:len(coin.History)-1]
			}
			coin.History = append(coin.History, PricePoint{Time: quoteUnix, Millis: quoteMillis, Price: coin.Price})
		}

		// Calculate 24h
		coin.Has24h = false
		if coin.Open24h > 0 && !coin.OpenTime.IsZero() && !coin.CloseTime.IsZero() {
			coin.Has24h = true
			coin.Anchor24h = coin.Open24h
			coin.Time24h = coin.OpenTime
			coin.Change24h = (coin.Price - coin.Open24h) / coin.Open24h * 100
		}

		// Calculate 5m
		if anchor, ok := findAnchorMillis(coin.History, quoteMillis-300000, 45000); ok && anchor.Price > 0 {
			coin.Has5m = true
			coin.Anchor5m = anchor.Price
			coin.Time5m = time.UnixMilli(pointMillis(anchor))
			coin.Change5m = (coin.Price - anchor.Price) / anchor.Price * 100
		} else {
			coin.Has5m = false
		}

		// Calculate 1h
		if anchor, ok := findAnchorMillis(coin.History, quoteMillis-3600000, 180000); ok && anchor.Price > 0 {
			coin.Has1h = true
			coin.Anchor1h = anchor.Price
			coin.Time1h = time.UnixMilli(pointMillis(anchor))
			coin.Change1h = (coin.Price - anchor.Price) / anchor.Price * 100
		} else {
			coin.Has1h = false
		}

		// Calculate 4h
		if anchor, ok := findAnchorMillis(coin.History, quoteMillis-14400000, 600000); ok && anchor.Price > 0 {
			coin.Has4h = true
			coin.Anchor4h = anchor.Price
			coin.Time4h = time.UnixMilli(pointMillis(anchor))
			coin.Change4h = (coin.Price - anchor.Price) / anchor.Price * 100
		} else {
			coin.Has4h = false
		}

		if !finite(coin.Change5m) {
			coin.Has5m = false
			coin.Change5m = 0
		}
		if !finite(coin.Change1h) {
			coin.Has1h = false
			coin.Change1h = 0
		}
		if !finite(coin.Change4h) {
			coin.Has4h = false
			coin.Change4h = 0
		}
		if !finite(coin.Change24h) {
			coin.Has24h = false
			coin.Change24h = 0
		}
		// Check trigger conditions
		if cfg.Enabled && cfg.NotifyWechat {
			for _, w := range windows {
				var has bool
				var change, anchorPrice float64
				var anchorTime time.Time
				switch w.name {
				case "5m":
					has, change, anchorPrice, anchorTime = coin.Has5m, coin.Change5m, coin.Anchor5m, coin.Time5m
				case "1h":
					has, change, anchorPrice, anchorTime = coin.Has1h, coin.Change1h, coin.Anchor1h, coin.Time1h
				case "4h":
					has, change, anchorPrice, anchorTime = coin.Has4h, coin.Change4h, coin.Anchor4h, coin.Time4h
				case "24h":
					has, change, anchorPrice, anchorTime = coin.Has24h, coin.Change24h, coin.Anchor24h, coin.Time24h
				}

				if !has || anchorPrice <= 0 || w.threshold <= 0 {
					continue
				}

				absChange := math.Abs(change)
				if absChange >= w.threshold {
					direction := "up"
					if change < 0 {
						direction = "down"
					}
					// User directive: 比如24小时超过80的警报触发了一次微信通知，那么4小时内，24小时指标超过81 82 83 84% 都不会重复触发。
					// 同一个币（跨现货与合约统一以 Symbol 维度）、同一个触发条件（周期），4小时内只触发一次通知
					cooldownKey := fmt.Sprintf("%s:%s", coin.Symbol, w.name)
					lastAlert, exists := s.lastAlerts[cooldownKey]
					cd := cfg.Cooldown
					if cd <= 0 {
						continue
					}
					if _, reserved := s.reservations[cooldownKey]; !reserved && (!exists || now.Sub(lastAlert) >= cd) && s.recorder != nil {
						id := randomHex(16)
						s.reservations[cooldownKey] = id
						feed := "spot"
						if coin.Market == "binance_futures" {
							feed = "futures"
						}
						alertsToTrigger = append(alertsToTrigger, model.Event{
							ID:          id,
							RuleID:      fmt.Sprintf("extreme-%s-%s-%s", coin.Market, coin.Symbol, w.name),
							WebhookID:   "", // 极端监控警报不触发 webhook，仅微信发送通知
							Market:      coin.Market,
							Symbol:      coin.Symbol,
							Feed:        feed,
							Direction:   direction,
							Window:      w.windowStr,
							Threshold:   w.threshold,
							Change:      change,
							Price:       coin.Price,
							AnchorPrice: anchorPrice,
							AnchorTime:  anchorTime,
							QuoteTime:   coin.QuoteTime,
							CreatedAt:   now,
							ExpiresAt:   now.Add(5 * time.Minute),
						})
					}
				}
			}
		}
	}

	// Bounded Top10 insertion avoids sorting/copying the entire universe while
	// holding the ingestion lock. Build/format each row only once.
	for _, w := range []string{"24h", "4h", "1h", "5m"} {
		if cap(s.gainers[w]) != 10 {
			s.gainers[w] = make([]RankItem, 0, 10)
		} else {
			s.gainers[w] = s.gainers[w][:0]
		}
		if cap(s.losers[w]) != 10 {
			s.losers[w] = make([]RankItem, 0, 10)
		} else {
			s.losers[w] = s.losers[w][:0]
		}
	}
	for i := range s.marketBoards {
		s.marketBoards[i].reset()
	}
	for _, coin := range s.coins {
		if !s.freshCoin(coin, now) {
			continue
		}
		item := RankItem{Symbol: coin.Symbol, Market: coin.Market, Price: coin.Price,
			Change5m: coin.Change5m, Has5m: coin.Has5m, Change1h: coin.Change1h, Has1h: coin.Has1h,
			Change4h: coin.Change4h, Has4h: coin.Has4h, Change24h: coin.Change24h, Has24h: coin.Has24h,
			Volume24h: coin.Volume24h, QuoteTime: formatTime(coin.QuoteTime)}
		b := &s.marketBoards[0]
		if coin.Market == "binance_futures" {
			b = &s.marketBoards[1]
		}
		for _, w := range []struct {
			name   string
			has    bool
			change float64
		}{
			{"5m", coin.Has5m, coin.Change5m}, {"1h", coin.Has1h, coin.Change1h}, {"4h", coin.Has4h, coin.Change4h}, {"24h", coin.Has24h, coin.Change24h},
		} {
			if !w.has || !finite(w.change) {
				continue
			}
			item.Change = w.change
			// Keep the legacy boards as top/bottom rankings regardless of sign.
			s.gainers[w.name] = insertRank(s.gainers[w.name], item, true)
			s.losers[w.name] = insertRank(s.losers[w.name], item, false)
			switch {
			case w.change > 0:
				b.gainers[w.name] = insertRank(b.gainers[w.name], item, true)
			case w.change < 0:
				b.losers[w.name] = insertRank(b.losers[w.name], item, false)
			}
		}
	}
	s.mu.Unlock()

	// Dispatch collected alerts outside lock
	if s.recorder != nil && len(alertsToTrigger) > 0 {
		for _, e := range alertsToTrigger {
			err := s.recorder.RecordEvent(ctx, e)
			key := e.Symbol + ":" + parseWindowName(e.Window)
			s.mu.Lock()
			if s.reservations[key] == e.ID {
				delete(s.reservations, key)
				if err == nil {
					if prev, ok := s.lastAlerts[key]; !ok || e.CreatedAt.After(prev) {
						s.lastAlerts[key] = e.CreatedAt
					}
				}
			}
			s.mu.Unlock()
			if err != nil {
				s.logger.Error("failed to record extreme alert", "err", err, "symbol", e.Symbol)
			} else {
				s.logger.Info("极端异动警报已触发", "market", e.Market, "symbol", e.Symbol, "window", e.Window, "change", e.Change, "threshold", e.Threshold)
			}
		}
	}
}

type rankBoards struct{ gainers, losers map[string][]RankItem }

func (b *rankBoards) reset() {
	if b.gainers == nil {
		b.gainers, b.losers = make(map[string][]RankItem, 4), make(map[string][]RankItem, 4)
	}
	for _, w := range []string{"24h", "4h", "1h", "5m"} {
		b.gainers[w], b.losers[w] = b.gainers[w][:0], b.losers[w][:0]
	}
}

func (s *Scanner) Status() StatusView {
	s.mu.RLock()
	defer s.mu.RUnlock()

	now := time.Now()
	spotCount := 0
	futCount := 0
	staleCount := 0
	for _, c := range s.coins {
		if !s.freshCoin(c, now) {
			staleCount++
			continue
		}
		if c.Market == "binance" {
			spotCount++
		} else {
			futCount++
		}
	}

	copyBoard := func(board map[string][]RankItem) map[string][]RankItem {
		out := make(map[string][]RankItem, 4)
		for _, w := range []string{"24h", "4h", "1h", "5m"} {
			out[w] = nil
			for _, item := range board[w] {
				if s.freshRank(item, now) {
					out[w] = append(out[w], item)
				}
			}
		}
		return out
	}

	lastStr := ""
	if !s.lastUpdate.IsZero() {
		lastStr = s.lastUpdate.Format(time.RFC3339)
	}

	return StatusView{
		SpotConnected: s.spotConnected, FuturesConnected: s.futuresConnected,
		LastReceive: formatTime(s.lastUpdate), SpotLastReceive: formatTime(s.spotLastReceive), FuturesLastReceive: formatTime(s.futuresLastReceive),
		StaleCount: staleCount, Scope: "USDT spot + USDⓈ-M USDT futures; excludes non-USDT and COIN-M; observed pairs, not exchange listing coverage",
		Window24hSource: "exchange statistics (actual O/C); spot 1d minute-aligned, up to <60s wider; futures rolling 24h; not a local exact window",
		Enabled:         s.cfg.Enabled,
		NotifyWechat:    s.cfg.NotifyWechat,
		LastUpdated:     lastStr,
		SpotCount:       spotCount,
		FuturesCount:    futCount,
		Config:          s.cfg,
		Gainers:         copyBoard(s.gainers),
		Losers:          copyBoard(s.losers),
		SpotGainers:     copyBoard(s.marketBoards[0].gainers),
		SpotLosers:      copyBoard(s.marketBoards[0].losers),
		FuturesGainers:  copyBoard(s.marketBoards[1].gainers),
		FuturesLosers:   copyBoard(s.marketBoards[1].losers),
	}
}

func randomHex(bytesLen int) string {
	b := make([]byte, bytesLen)
	if _, err := rand.Read(b); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b)
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format(time.RFC3339Nano)
}

// Caller holds mu; the cached row's age is independent of its mutable coin.
func (s *Scanner) freshRank(item RankItem, now time.Time) bool {
	quote, err := time.Parse(time.RFC3339Nano, item.QuoteTime)
	c := s.coins[item.Market+":"+item.Symbol]
	return err == nil && now.Sub(quote) >= -5*time.Second && now.Sub(quote) <= 120*time.Second && c != nil && s.freshCoin(c, now)
}

// Caller holds mu; transport connection alone never revalidates cached quotes.
func (s *Scanner) freshCoin(c *CoinData, now time.Time) bool {
	connected := (c.Market == "binance" && s.spotConnected) || (c.Market == "binance_futures" && s.futuresConnected)
	age := now.Sub(c.QuoteTime)
	return connected && c.Eligible && finite(c.Price) && c.Price > 0 && finite(c.Open24h) && finite(c.Volume24h) && age >= -5*time.Second && age <= 120*time.Second && !c.LastReceive.IsZero() && now.Sub(c.LastReceive) <= 120*time.Second
}

// ReplaceCooldowns replaces database-local cooldown state.
func (s *Scanner) ReplaceCooldowns(events []model.Event) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.lastAlerts)
	clear(s.reservations)
	s.restoreCooldownsLocked(events, time.Now())
}

const historyRetentionSeconds int64 = 15300 // 4h15m, including anchor tolerance.
const maxHistoryPoints = 3062               // one actual-source sample per >=5s.
const maxCoins = 4096                       // combined spot/futures identities; existing quotes still update.

func pruneHistory(history []PricePoint, cutoff int64) []PricePoint {
	first := sort.Search(len(history), func(i int) bool { return history[i].Time >= cutoff })
	if first == len(history) {
		return nil
	}
	if first > 0 {
		copy(history, history[first:])
		history = history[:len(history)-first]
	}
	if len(history) > maxHistoryPoints {
		copy(history, history[len(history)-maxHistoryPoints:])
		history = history[:maxHistoryPoints]
	}
	if cap(history) != maxHistoryPoints {
		bounded := make([]PricePoint, len(history), maxHistoryPoints)
		copy(bounded, history)
		history = bounded
	}
	return history
}

func insertRank(items []RankItem, item RankItem, descending bool) []RankItem {
	at := 0
	for at < len(items) {
		prev := items[at]
		better := item.Change < prev.Change
		if descending {
			better = item.Change > prev.Change
		}
		if item.Change == prev.Change {
			better = item.Symbol < prev.Symbol || (item.Symbol == prev.Symbol && item.Market < prev.Market)
		}
		if better {
			break
		}
		at++
	}
	if at >= 10 {
		return items
	}
	if len(items) < 10 {
		items = append(items, RankItem{})
	}
	copy(items[at+1:], items[at:len(items)-1])
	items[at] = item
	return items
}

// URLs returns an atomic snapshot of the stream endpoints.
func (s *Scanner) URLs() (string, string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.spotURL, s.futuresURL
}
