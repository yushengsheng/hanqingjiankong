package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"marketwatch/internal/model"
)

// Binance reads public Binance spot trades and closed minute bars.
type Binance struct {
	baseURL string
	client  *http.Client
}

func NewBinance(baseURL string, client *http.Client) *Binance {
	return &Binance{baseURL: baseURL, client: noRedirectClient(client)}
}

func (b *Binance) Anchor(ctx context.Context, symbol string, target time.Time, tolerance time.Duration) (model.Quote, error) {
	if !validSymbol(symbol) || !validRange(target, tolerance) {
		return model.Quote{}, errors.New("invalid market request parameters")
	}
	var bars [][]json.RawMessage
	query := url.Values{"symbol": {symbol}, "interval": {"1m"}, "endTime": {strconv.FormatInt(target.UnixMilli(), 10)}, "limit": {"2"}}
	if err := getJSON(ctx, b.client, b.baseURL, "/api/v3/klines", query, nil, &bars); err != nil {
		return model.Quote{}, err
	}
	if len(bars) > 2 {
		return model.Quote{}, errResponse
	}
	var best model.Quote
	for _, bar := range bars {
		if len(bar) < 7 {
			return model.Quote{}, errResponse
		}
		var openTime, closeTime int64
		var priceText string
		if json.Unmarshal(bar[0], &openTime) != nil || json.Unmarshal(bar[6], &closeTime) != nil || json.Unmarshal(bar[4], &priceText) != nil {
			return model.Quote{}, errResponse
		}
		if !validTime(time.UnixMilli(openTime)) || openTime%time.Minute.Milliseconds() != 0 || closeTime-openTime != time.Minute.Milliseconds()-1 {
			return model.Quote{}, errResponse
		}
		price, err := strconv.ParseFloat(priceText, 64)
		timestamp := time.UnixMilli(closeTime).UTC()
		if err != nil || !validPrice(price) || !validTime(timestamp) {
			return model.Quote{}, errResponse
		}
		if !timestamp.After(target) && target.Sub(timestamp) <= tolerance && timestamp.After(best.Time) {
			best = model.Quote{Market: "binance", Symbol: symbol, Feed: "spot", Price: price, Time: timestamp}
		}
	}
	if best.Time.IsZero() {
		return model.Quote{}, ErrNoHistory
	}
	return best, nil
}

func (b *Binance) Latest(ctx context.Context, symbol string) (model.Quote, error) {
	if !validSymbol(symbol) {
		return model.Quote{}, errors.New("invalid market request parameters")
	}
	var trades []struct {
		Price float64 `json:"p,string"`
		Time  int64   `json:"T"`
	}
	if err := getJSON(ctx, b.client, b.baseURL, "/api/v3/aggTrades", url.Values{"symbol": {symbol}, "limit": {"1"}}, nil, &trades); err != nil {
		return model.Quote{}, err
	}
	if len(trades) != 1 || !validPrice(trades[0].Price) || !validTime(time.UnixMilli(trades[0].Time)) {
		return model.Quote{}, errResponse
	}
	return model.Quote{Market: "binance", Symbol: symbol, Feed: "spot", Price: trades[0].Price, Time: time.UnixMilli(trades[0].Time).UTC()}, nil
}
