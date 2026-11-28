package model

import (
	"math"
	"time"
)

const (
	BinanceStockMidpointFeed = "binance-stock-midpoint"
	MaxStockSpreadPercent    = 1.0
)

// Quote is a source-identified trade, midpoint or closed-bar price with its market timestamp.
type Quote struct {
	Bid           float64   `json:"bid,omitempty"`
	Ask           float64   `json:"ask,omitempty"`
	Phase         string    `json:"phase,omitempty"`
	TradingStatus string    `json:"trading_status,omitempty"`
	Market        string    `json:"market"`
	Symbol        string    `json:"symbol"`
	Feed          string    `json:"feed"`
	Price         float64   `json:"price"`
	Time          time.Time `json:"time"`
}

// StockSpreadPercent checks the raw bid, ask and midpoint together before
// measuring the spread relative to the midpoint.
func (q Quote) StockSpreadPercent() (float64, bool) {
	if !(q.Bid > 0 && q.Ask >= q.Bid) || math.IsInf(q.Ask, 0) || q.Price != q.Bid+(q.Ask-q.Bid)/2 {
		return 0, false
	}
	return (q.Ask - q.Bid) / q.Price * 100, true
}

// StockSpreadExceedsLimit tolerates binary rounding at the decimal boundary,
// not a market-price tick (the tolerance is in percentage points).
func StockSpreadExceedsLimit(percent float64) bool {
	return percent > MaxStockSpreadPercent+1e-12
}

type Rule struct {
	ID              string
	WebhookID       string `json:"WebhookID,omitempty"`
	Market          string
	Symbol          string
	Window          time.Duration
	Threshold       float64
	Direction       string
	Cooldown        time.Duration
	ResetRatio      float64
	AnchorTolerance time.Duration
	MaxPriceAge     time.Duration
}

type Event struct {
	ID            string    `json:"event_id"`
	Test          bool      `json:"test,omitempty"`
	WebhookStatus string    `json:"webhook_status,omitempty"`
	Message       string    `json:"message,omitempty"`
	RuleID        string    `json:"rule_id"`
	WebhookID     string    `json:"webhook_id,omitempty"`
	Market        string    `json:"market"`
	Symbol        string    `json:"symbol"`
	Feed          string    `json:"feed"`
	Direction     string    `json:"direction"`
	Window        string    `json:"window"`
	Threshold     float64   `json:"threshold_percent"`
	Change        float64   `json:"change_percent"`
	Price         float64   `json:"price"`
	AnchorPrice   float64   `json:"anchor_price"`
	AnchorTime    time.Time `json:"anchor_time"`
	QuoteTime     time.Time `json:"quote_time"`
	CreatedAt     time.Time `json:"created_at"`
	ExpiresAt     time.Time `json:"expires_at"`
}
