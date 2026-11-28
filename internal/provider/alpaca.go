package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"marketwatch/internal/model"
)

type Alpaca struct {
	dataURL, tradingURL, key, secret, feed string
	client                                 *http.Client
	clockMu                                sync.Mutex
	clockUntil                             time.Time
	clockOpen                              bool
}

func NewAlpaca(dataURL, tradingURL, key, secret, feed string, client *http.Client) *Alpaca {
	return &Alpaca{dataURL: dataURL, tradingURL: tradingURL, key: key, secret: secret, feed: feed, client: noRedirectClient(client)}
}

func (a *Alpaca) headers() http.Header {
	return http.Header{"Apca-Api-Key-Id": {a.key}, "Apca-Api-Secret-Key": {a.secret}}
}

func (a *Alpaca) regularSession(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.clockMu.Lock()
	cached, open := time.Now().Before(a.clockUntil), a.clockOpen
	a.clockMu.Unlock()
	if !cached {
		var clock struct {
			Open      *bool     `json:"is_open"`
			Timestamp time.Time `json:"timestamp"`
		}
		if err := getJSON(ctx, a.client, a.tradingURL, "/v2/clock", nil, a.headers(), &clock); err != nil {
			return err
		}
		age := time.Since(clock.Timestamp)
		if clock.Open == nil || !validTime(clock.Timestamp) || age > 30*time.Second || age < -5*time.Second {
			return errResponse
		}
		open = *clock.Open
		a.clockMu.Lock()
		a.clockOpen = open
		a.clockUntil = time.Now().Add(time.Second)
		a.clockMu.Unlock()
	}
	if !open {
		return ErrMarketClosed
	}
	return nil
}

func (a *Alpaca) Anchor(ctx context.Context, symbol string, target time.Time, tolerance time.Duration) (model.Quote, error) {
	if a.key == "" || a.secret == "" {
		return model.Quote{}, errors.New("Alpaca credentials are required")
	}
	if !validSymbol(symbol) || (a.feed != "iex" && a.feed != "sip") {
		return model.Quote{}, errors.New("invalid market request parameters")
	}
	if !validRange(target, tolerance) {
		return model.Quote{}, errors.New("invalid market request parameters")
	}
	query := url.Values{"timeframe": {"1Min"}, "start": {target.Add(-tolerance).Add(-time.Minute).UTC().Format(time.RFC3339Nano)}, "end": {target.UTC().Format(time.RFC3339Nano)}, "adjustment": {"split"}, "feed": {a.feed}, "sort": {"desc"}, "limit": {"100"}}
	seen := make(map[string]bool)
	for page := 0; page < 5; page++ {
		var response struct {
			Bars json.RawMessage `json:"bars"`
			Next string          `json:"next_page_token"`
		}
		if err := getJSON(ctx, a.client, a.dataURL, "/v2/stocks/"+url.PathEscape(symbol)+"/bars", query, a.headers(), &response); err != nil {
			return model.Quote{}, err
		}
		var bars []struct {
			Time  time.Time `json:"t"`
			Close float64   `json:"c"`
		}
		if len(response.Bars) == 0 || json.Unmarshal(response.Bars, &bars) != nil {
			return model.Quote{}, errResponse
		}
		if len(bars) > 100 || len(response.Next) > 4096 || (response.Next != "" && seen[response.Next]) {
			return model.Quote{}, errResponse
		}
		var best model.Quote
		for _, bar := range bars {
			if !validTime(bar.Time) || !bar.Time.Equal(bar.Time.Truncate(time.Minute)) || !validPrice(bar.Close) {
				return model.Quote{}, errResponse
			}
			closed := bar.Time.Add(time.Minute).UTC()
			if !closed.After(target) && target.Sub(closed) <= tolerance && closed.After(best.Time) {
				best = model.Quote{Market: "alpaca", Symbol: symbol, Feed: a.feed, Price: bar.Close, Time: closed}
			}
		}
		if !best.Time.IsZero() {
			return best, nil
		}
		if response.Next == "" {
			return model.Quote{}, ErrNoHistory
		}
		seen[response.Next] = true
		query.Set("page_token", response.Next)
	}
	return model.Quote{}, ErrNoHistory
}

func (a *Alpaca) Latest(ctx context.Context, symbol string) (model.Quote, error) {
	if a.key == "" || a.secret == "" {
		return model.Quote{}, errors.New("Alpaca credentials are required")
	}
	if !validSymbol(symbol) || (a.feed != "iex" && a.feed != "sip") {
		return model.Quote{}, errors.New("invalid market request parameters")
	}
	if err := a.regularSession(ctx); err != nil {
		return model.Quote{}, err
	}
	var response struct {
		Trades map[string]struct {
			Price float64   `json:"p"`
			Time  time.Time `json:"t"`
		} `json:"trades"`
	}
	if err := getJSON(ctx, a.client, a.dataURL, "/v2/stocks/trades/latest", url.Values{"symbols": {symbol}, "feed": {a.feed}}, a.headers(), &response); err != nil {
		return model.Quote{}, err
	}
	trade, ok := response.Trades[symbol]
	if !ok || !validPrice(trade.Price) || !validTime(trade.Time) {
		return model.Quote{}, errResponse
	}
	return model.Quote{Market: "alpaca", Symbol: symbol, Feed: a.feed, Price: trade.Price, Time: trade.Time.UTC()}, nil
}
