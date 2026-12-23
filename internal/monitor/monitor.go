package monitor

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/provider"
	"marketwatch/internal/store"
)

type Feed = provider.Feed

type Sender interface {
	Send(context.Context, model.Event) error
}

type Options struct {
	Watchlist                                            []WatchSymbol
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

// Result extends the same public quote fields used by the watchlist.
type Result struct {
	Observation
	Window      string    `json:"window"`
	RuleID      string    `json:"rule_id"`
	AnchorPrice float64   `json:"anchor_price,omitempty"`
	AnchorTime  time.Time `json:"anchor_time"`
	Change      float64   `json:"change_percent,omitempty"`
	EventID     string    `json:"event_id,omitempty"`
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
