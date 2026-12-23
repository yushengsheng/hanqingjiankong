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
type Binance struct{ binanceTrades }

func NewBinance(baseURL string, client *http.Client) *Binance {
	return &Binance{binanceTrades: binanceTrades{
		baseURL: baseURL, client: noRedirectClient(client),
		prefix: "/api/v3", market: "binance", feed: model.BinanceSpotFeed,
	}}
}

func (b *Binance) Latest(ctx context.Context, symbol string) (model.Quote, error) {
	if !validSymbol(symbol) {
		return model.Quote{}, errors.New("invalid market request parameters")
	}
	return b.latest(ctx, symbol, symbol)
}

func (b *Binance) Anchor(ctx context.Context, symbol string, target time.Time, tolerance time.Duration) (model.Quote, error) {
	if !validSymbol(symbol) || !validRange(target, tolerance) {
		return model.Quote{}, errors.New("invalid market request parameters")
	}
	return b.anchor(ctx, symbol, symbol, target, tolerance)
}

// Binance spot and USDT perpetual feeds use the same trade and minute-bar
// formats. The wire pair can differ from the symbol in the watchlist.
type binanceTrades struct {
	baseURL              string
	client               *http.Client
	prefix, market, feed string
	checkOHLC            bool
}

func (b *binanceTrades) latest(ctx context.Context, symbol, pair string) (model.Quote, error) {
	var trades []struct {
		Price float64 `json:"p,string"`
		Time  int64   `json:"T"`
	}
	query := url.Values{"symbol": {pair}, "limit": {"1"}}
	if err := getJSON(ctx, b.client, b.baseURL, b.prefix+"/aggTrades", query, &trades); err != nil {
		return model.Quote{}, err
	}
	if len(trades) != 1 || !validPrice(trades[0].Price) || !validTime(time.UnixMilli(trades[0].Time)) {
		return model.Quote{}, errResponse
	}
	return model.Quote{Market: b.market, Symbol: symbol, Feed: b.feed, Price: trades[0].Price, Time: time.UnixMilli(trades[0].Time).UTC()}, nil
}

func (b *binanceTrades) anchor(ctx context.Context, symbol, pair string, target time.Time, tolerance time.Duration) (model.Quote, error) {
	var bars []json.RawMessage
	query := url.Values{"symbol": {pair}, "interval": {"1m"}, "endTime": {strconv.FormatInt(target.UnixMilli(), 10)}, "limit": {"2"}}
	if err := getJSON(ctx, b.client, b.baseURL, b.prefix+"/klines", query, &bars); err != nil {
		return model.Quote{}, err
	}
	if len(bars) > 2 {
		return model.Quote{}, errResponse
	}
	var best model.Quote
	var bar kline
	for _, row := range bars {
		openTime, closeTime, ok := bar.read(row)
		var priceText string
		if !ok || json.Unmarshal(bar[4], &priceText) != nil {
			return model.Quote{}, errResponse
		}
		if !validTime(time.UnixMilli(openTime)) || openTime%time.Minute.Milliseconds() != 0 || closeTime-openTime != time.Minute.Milliseconds()-1 {
			return model.Quote{}, errResponse
		}
		price, err := strconv.ParseFloat(priceText, 64)
		timestamp := time.UnixMilli(closeTime).UTC()
		if err != nil || !validPrice(price) || !validTime(timestamp) || (b.checkOHLC && !bar.validOHLC(price)) {
			return model.Quote{}, errResponse
		}
		if !timestamp.After(target) && target.Sub(timestamp) <= tolerance && timestamp.After(best.Time) {
			best = model.Quote{Market: b.market, Symbol: symbol, Feed: b.feed, Price: price, Time: timestamp}
		}
	}
	if best.Time.IsZero() {
		return model.Quote{}, ErrNoHistory
	}
	return best, nil
}

// Only columns through close time are needed. Reuse their buffers across
// rows, skipping all trailing volume/trade fields without retaining them.
type kline [7]json.RawMessage

func (bar *kline) read(row json.RawMessage) (open, close int64, ok bool) {
	// JSON null would silently preserve the preceding row in a fixed array.
	if len(row) == 0 || row[0] != '[' || json.Unmarshal(row, bar) != nil {
		return 0, 0, false
	}
	open, openErr := strconv.ParseInt(string(bar[0]), 10, 64)
	close, closeErr := strconv.ParseInt(string(bar[6]), 10, 64)
	return open, close, openErr == nil && closeErr == nil
}

func (bar *kline) validOHLC(closePrice float64) bool {
	var prices [3]float64
	for i := range prices {
		var text string
		if json.Unmarshal(bar[i+1], &text) != nil {
			return false
		}
		price, err := strconv.ParseFloat(text, 64)
		if err != nil || !validPrice(price) {
			return false
		}
		prices[i] = price
	}
	open, high, low := prices[0], prices[1], prices[2]
	return low <= open && open <= high && low <= closePrice && closePrice <= high
}
