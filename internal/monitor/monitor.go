package monitor

import (
	"context"
	"database/sql"
	"errors"
	"log/slog"
	"math"
	"strings"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/provider"
	"marketwatch/internal/store"
)

type Feed interface {
	Latest(context.Context, string) (model.Quote, error)
	Anchor(context.Context, string, time.Time, time.Duration) (model.Quote, error)
}
type Sender interface {
	Send(context.Context, model.Event) error
}
type WatchSymbol struct {
	Market string `json:"market"`
	Symbol string `json:"symbol"`
}
type Observation struct {
	Bid           float64   `json:"bid,omitempty"`
	Ask           float64   `json:"ask,omitempty"`
	SpreadLimit   float64   `json:"spread_limit_percent,omitempty"`
	Phase         string    `json:"phase,omitempty"`
	TradingStatus string    `json:"trading_status,omitempty"`
	Market        string    `json:"market"`
	Symbol        string    `json:"symbol"`
	Status        string    `json:"status"`
	Price         float64   `json:"price,omitempty"`
	QuoteTime     time.Time `json:"quote_time"`
	Feed          string    `json:"feed,omitempty"`
	Detail        string    `json:"detail,omitempty"`
}

// Observe fetches latest prices only. It never reads or changes alert state.
func (m *Monitor) Observe(ctx context.Context, now time.Time) []Observation {
	results := make([]Observation, 0, len(m.opt.Watchlist))
	seen := map[WatchSymbol]bool{}
	for _, watch := range m.opt.Watchlist {
		if seen[watch] {
			continue
		}
		seen[watch] = true
		result := Observation{Market: watch.Market, Symbol: watch.Symbol, Status: "unavailable"}
		feed := m.opt.ObservationFeeds[watch.Market]
		if feed == nil {
			result.Detail = "observation provider unavailable"
			results = append(results, result)
			continue
		}
		c, cancel := context.WithTimeout(ctx, m.opt.RequestTimeout)
		q, err := feed.Latest(c, watch.Symbol)
		cancel()
		if q.Feed == "binance-stock-midpoint" || errors.Is(err, provider.ErrStreamDisconnected) || errors.Is(err, provider.ErrMarketHalted) {
			checkedAt := time.Now().UTC()
			if checkedAt.Before(now) {
				checkedAt = now
			}
			if displayStockQuote(q, watch.Market, watch.Symbol, checkedAt) {
				result.Price, result.QuoteTime, result.Feed = q.Price, q.Time, q.Feed
				result.Bid, result.Ask, result.Phase, result.TradingStatus = q.Bid, q.Ask, q.Phase, q.TradingStatus
			}
			if status, detail := stockUnavailable(q, err); status != "" {
				result.Status, result.Detail = status, detail
				results = append(results, result)
				continue
			}
			if !validStockMidpoint(q) {
				result = Observation{Market: watch.Market, Symbol: watch.Symbol, Status: "unavailable", Detail: "invalid stock midpoint quote"}
				results = append(results, result)
				continue
			}
			if q.Time.IsZero() || q.Time.After(checkedAt) || checkedAt.Sub(q.Time) > 30*time.Second {
				result.Status, result.Detail = "stale", "invalid, future or stale stock midpoint quote"
				if q.Time.IsZero() || q.Time.After(checkedAt) {
					result = Observation{Market: watch.Market, Symbol: watch.Symbol, Status: "unavailable", Detail: "invalid stock quote timestamp"}
				}
				results = append(results, result)
				continue
			}
		}
		if err != nil {
			result.Detail = "market data request unavailable; check network and feed access"
			if errors.Is(err, provider.ErrMarketClosed) {
				result.Status = "market_closed"
				result.Detail = "market regular session is closed"
			}
			results = append(results, result)
			continue
		}
		checkedAt := time.Now().UTC()
		if checkedAt.Before(now) {
			checkedAt = now
		}
		if q.Market != watch.Market || q.Symbol != watch.Symbol || q.Feed == "" || q.Price <= 0 || math.IsNaN(q.Price) || math.IsInf(q.Price, 0) || q.Time.IsZero() || q.Time.After(checkedAt.Add(5*time.Second)) {
			result.Detail = "invalid observation quote"
			results = append(results, result)
			continue
		}
		if stockSpreadTooWide(q) {
			result.Status, result.Detail, result.SpreadLimit = "wide_spread", wideSpreadDetail, model.MaxStockSpreadPercent
			results = append(results, result)
			continue
		}
		result.Price, result.QuoteTime, result.Feed = q.Price, q.Time, q.Feed
		result.Status = "watching"
		result.Bid, result.Ask, result.Phase, result.TradingStatus = q.Bid, q.Ask, q.Phase, q.TradingStatus
		if watch.Market == "alpaca" && q.Feed == "yahoo-public" {
			result.Status = "delayed"
			result.Detail = "public reference; may be delayed or outside market hours"
		} else if checkedAt.Sub(q.Time) > 2*time.Minute {
			result.Status = "stale"
			result.Detail = "latest quote is stale"
		}
		if q.Feed == "binance-stock-midpoint" && result.Status == "watching" {
			if err := m.opt.Store.PutQuotes(ctx, []model.Quote{q}); err != nil {
				result.Status, result.Detail = "storage_error", "price storage failed"
			}
		}
		results = append(results, result)
	}
	return results
}

type Options struct {
	Watchlist                                            []WatchSymbol
	ObservationFeeds                                     map[string]Feed
	Store                                                *store.Store
	Rules                                                []model.Rule
	Feeds                                                map[string]Feed
	Sender                                               Sender
	DryRun                                               bool
	TTL, HistoryRetention, RequestTimeout, RetryInterval time.Duration
	MaxAttempts                                          int
	Retryable                                            func(error) bool
	Logger                                               *slog.Logger
}
type Monitor struct {
	opt       Options
	lastPrune time.Time
}
type Result struct {
	Bid           float64   `json:"bid,omitempty"`
	Ask           float64   `json:"ask,omitempty"`
	SpreadLimit   float64   `json:"spread_limit_percent,omitempty"`
	Phase         string    `json:"phase,omitempty"`
	TradingStatus string    `json:"trading_status,omitempty"`
	Market        string    `json:"market"`
	Symbol        string    `json:"symbol"`
	Window        string    `json:"window"`
	RuleID        string    `json:"rule_id"`
	Status        string    `json:"status"`
	Price         float64   `json:"price,omitempty"`
	QuoteTime     time.Time `json:"quote_time"`
	AnchorPrice   float64   `json:"anchor_price,omitempty"`
	AnchorTime    time.Time `json:"anchor_time"`
	Change        float64   `json:"change_percent,omitempty"`
	Feed          string    `json:"feed,omitempty"`
	EventID       string    `json:"event_id,omitempty"`
	Detail        string    `json:"detail,omitempty"`
}

func New(opt Options) (*Monitor, error) {
	if opt.Store == nil || opt.TTL <= 0 || opt.RequestTimeout <= 0 || opt.HistoryRetention <= 0 || opt.MaxAttempts < 1 || opt.RetryInterval <= 0 {
		return nil, errors.New("invalid monitor options")
	}
	if !opt.DryRun && len(opt.Rules) > 0 && opt.Sender == nil {
		return nil, errors.New("live monitor requires webhook sender")
	}
	for _, r := range opt.Rules {
		if opt.Feeds[r.Market] == nil {
			return nil, errors.New("missing market provider")
		}
	}
	if opt.Logger == nil {
		opt.Logger = slog.Default()
	}
	if opt.Retryable == nil {
		opt.Retryable = func(error) bool { return false }
	}
	return &Monitor{opt: opt}, nil
}
func valid(q model.Quote, r model.Rule, now time.Time) bool {
	if q.Feed == "binance-stock-midpoint" && (q.Time.After(now) || now.Sub(q.Time) > 30*time.Second) {
		return false
	}
	return (q.Feed != "binance-stock-midpoint" || validStockMidpoint(q)) && q.Market == r.Market && q.Symbol == r.Symbol && q.Feed != "" && q.Price > 0 && !math.IsNaN(q.Price) && !math.IsInf(q.Price, 0) && !q.Time.IsZero() && !q.Time.After(now.Add(5*time.Second)) && now.Sub(q.Time) <= r.MaxPriceAge
}

func validStockMidpoint(q model.Quote) bool {
	_, ok := q.StockSpreadPercent()
	return ok
}

const wideSpreadDetail = "stock bid-ask spread above limit; display only, alerts suspended"

func stockSpreadTooWide(q model.Quote) bool {
	if q.Feed != model.BinanceStockMidpointFeed {
		return false
	}
	spread, ok := q.StockSpreadPercent()
	return ok && model.StockSpreadExceedsLimit(spread)
}

func displayStockQuote(q model.Quote, market, symbol string, now time.Time) bool {
	return q.Feed == "binance-stock-midpoint" && validStockMidpoint(q) && q.Market == market && q.Symbol == symbol && !q.Time.IsZero() && !q.Time.After(now)
}

func stockUnavailable(q model.Quote, err error) (string, string) {
	switch {
	case errors.Is(err, provider.ErrStreamDisconnected):
		return "disconnected", "stock quote stream disconnected; last verified price is unavailable for alerts"
	case errors.Is(err, provider.ErrMarketHalted):
		return "market_halted", "stock trading halted; alerts suspended"
	case errors.Is(err, provider.ErrMarketClosed):
		return "market_closed", "stock market phase is closed; alerts suspended"
	case err != nil:
		return "unavailable", "stock quote unavailable; alerts suspended"
	case strings.EqualFold(q.Phase, "C"):
		return "market_closed", "stock market phase is closed; alerts suspended"
	case q.TradingStatus != "" && !strings.EqualFold(q.TradingStatus, "TRADING_RESUMED") && !strings.EqualFold(q.TradingStatus, "SHORT_SALE_RESTRICTED"):
		return "market_halted", "stock trading halted or unavailable; alerts suspended"
	}
	return "", ""
}

// Tick performs bounded polling and state transitions, never network notification.
func (m *Monitor) Tick(ctx context.Context, now time.Time) []Result {
	type fetched struct {
		q   model.Quote
		err error
	}
	cache := map[string]fetched{}
	results := make([]Result, 0, len(m.opt.Rules))
	for _, r := range m.opt.Rules {
		result := Result{RuleID: r.ID, Market: r.Market, Symbol: r.Symbol, Window: r.Window.String()}
		key := r.Market + ":" + r.Symbol
		item, ok := cache[key]
		if !ok {
			c, cancel := context.WithTimeout(ctx, m.opt.RequestTimeout)
			q, err := m.opt.Feeds[r.Market].Latest(c, r.Symbol)
			cancel()
			item = fetched{q, err}
			cache[key] = item
		}
		if item.q.Feed == "binance-stock-midpoint" || errors.Is(item.err, provider.ErrStreamDisconnected) || errors.Is(item.err, provider.ErrMarketHalted) {
			q := item.q
			if displayStockQuote(q, r.Market, r.Symbol, time.Now().UTC()) {
				result.Price, result.QuoteTime, result.Feed = q.Price, q.Time, q.Feed
				result.Bid, result.Ask, result.Phase, result.TradingStatus = q.Bid, q.Ask, q.Phase, q.TradingStatus
			}
			if status, detail := stockUnavailable(q, item.err); status != "" {
				result.Status, result.Detail = status, detail
				results = append(results, result)
				continue
			}
		}
		if item.err != nil {
			result.Status = "unavailable"
			result.Detail = "market closed or provider request unavailable; check feed access and network"
			if errors.Is(item.err, provider.ErrCredentialsMissing) {
				result.Status = "credentials_required"
				result.Detail = "configure private market credentials to enable alerts"
			}
			results = append(results, result)
			continue
		}
		checkedAt := time.Now().UTC()
		if checkedAt.Before(now) {
			checkedAt = now
		}
		q := item.q
		if q.Feed == "yahoo-public" {
			result.Status = "unavailable"
			result.Detail = "public reference data cannot be used for alerts"
			results = append(results, result)
			continue
		}
		result.Price = q.Price
		result.QuoteTime = q.Time
		result.Feed = q.Feed
		result.Bid, result.Ask, result.Phase, result.TradingStatus = q.Bid, q.Ask, q.Phase, q.TradingStatus
		if !valid(q, r, checkedAt) {
			result.Status = "stale"
			result.Detail = "invalid, future or stale current price"
			results = append(results, result)
			continue
		}
		if stockSpreadTooWide(q) {
			result.Status, result.Detail, result.SpreadLimit = "wide_spread", wideSpreadDetail, model.MaxStockSpreadPercent
			results = append(results, result)
			continue
		}
		if err := m.opt.Store.PutQuotes(ctx, []model.Quote{q}); err != nil {
			result.Status = "storage_error"
			result.Detail = "price storage failed"
			results = append(results, result)
			continue
		}
		target := q.Time.Add(-r.Window)
		var a model.Quote
		var err error
		// Split-adjusted stocks always use the provider's anchor; do not reuse stale
		// pre-split local prices as a new reference after a corporate action.
		if r.Market == "alpaca" && (q.Feed == "iex" || q.Feed == "sip") {
			err = sql.ErrNoRows
		} else {
			a, err = m.opt.Store.Anchor(ctx, q.Market, q.Symbol, q.Feed, target, r.AnchorTolerance)
		}
		if err != nil {
			if !errors.Is(err, sql.ErrNoRows) {
				result.Status = "storage_error"
				result.Detail = "reference lookup failed"
				results = append(results, result)
				continue
			}
			if q.Feed == "binance-stock-midpoint" {
				result.Status = "warming_up"
				result.Detail = "accumulating stock midpoint history for " + r.Window.String()
				results = append(results, result)
				continue
			}
			c, cancel := context.WithTimeout(ctx, m.opt.RequestTimeout)
			a, err = m.opt.Feeds[r.Market].Anchor(c, r.Symbol, target, r.AnchorTolerance)
			cancel()
			if err != nil {
				result.Status = "warming_up"
				result.Detail = "historical reference unavailable"
				results = append(results, result)
				continue
			}
			// Reject missing/forward references before polluting local historical storage.
			if a.Market != q.Market || a.Symbol != q.Symbol || a.Feed != q.Feed || a.Price <= 0 || math.IsNaN(a.Price) || math.IsInf(a.Price, 0) || a.Time.IsZero() || a.Time.After(target) || target.Sub(a.Time) > r.AnchorTolerance {
				result.Status = "invalid_reference"
				results = append(results, result)
				continue
			}
			if err = m.opt.Store.PutQuotes(ctx, []model.Quote{a}); err != nil {
				result.Status = "storage_error"
				result.Detail = "reference storage failed"
				results = append(results, result)
				continue
			}
		}
		result.AnchorPrice = a.Price
		result.AnchorTime = a.Time
		result.Change = (q.Price/a.Price - 1) * 100
		evaluatedAt := time.Now().UTC()
		if evaluatedAt.Before(checkedAt) {
			evaluatedAt = checkedAt
		}
		event, err := m.opt.Store.Evaluate(ctx, r, q, a, evaluatedAt, m.opt.TTL, m.opt.DryRun)
		if err != nil {
			result.Status = "evaluation_error"
			result.Detail = "rule evaluation failed"
		} else if event != nil {
			result.Status = "triggered"
			result.EventID = event.ID
			m.opt.Logger.Warn("行情达到阈值", "event_id", event.ID, "rule", r.ID, "change_percent", event.Change, "dry_run", m.opt.DryRun)
		} else {
			result.Status = "observed"
		}
		results = append(results, result)
	}
	if m.lastPrune.IsZero() || now.Sub(m.lastPrune) >= time.Hour {
		if err := m.opt.Store.Prune(ctx, now.Add(-m.opt.HistoryRetention)); err != nil {
			m.opt.Logger.Error("历史清理失败")
		} else {
			m.lastPrune = now
		}
	}
	return results
}

// Deliver is called by a dedicated worker; it cannot stall price collection.
func (m *Monitor) Deliver(ctx context.Context, now time.Time) error {
	if m.opt.DryRun || len(m.opt.Rules) == 0 {
		return nil
	}
	deliveryAt := time.Now().UTC()
	if deliveryAt.Before(now) {
		deliveryAt = now
	}
	jobs, err := m.opt.Store.Due(ctx, deliveryAt, 20)
	if err != nil {
		return err
	}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		at := time.Now().UTC()
		if at.Before(now) {
			at = now
		}
		if j.Attempts >= m.opt.MaxAttempts {
			if err = m.opt.Store.FinishAttempt(ctx, j.Event.ID, "failed", at, "attempt limit reached; previous send may be ambiguous"); err != nil {
				return err
			}
			continue
		}
		claimed, e := m.opt.Store.BeginAttempt(ctx, j.Event.ID, at, m.opt.MaxAttempts)
		if e != nil {
			return e
		}
		if !claimed {
			continue
		}
		e = m.opt.Sender.Send(ctx, j.Event)
		if e == nil {
			err = m.opt.Store.FinishAttempt(ctx, j.Event.ID, "accepted", at, "")
			m.opt.Logger.Info("Webhook 已接受（不代表电话拨通）", "event_id", j.Event.ID)
		} else {
			status := "failed"
			next := at
			if j.Attempts+1 < m.opt.MaxAttempts && m.opt.Retryable(e) {
				next = at.Add(m.opt.RetryInterval * time.Duration(1<<j.Attempts))
				if next.Before(j.Event.ExpiresAt) {
					status = "pending"
				}
			}
			// Do not persist arbitrary sender errors; URLs or authorization values may be embedded.
			err = m.opt.Store.FinishAttempt(ctx, j.Event.ID, status, next, "webhook send failed; acceptance may be ambiguous")
			m.opt.Logger.Error("Webhook 发送失败", "event_id", j.Event.ID, "status", status)
		}
		if err != nil {
			return err
		}
	}
	return nil
}
