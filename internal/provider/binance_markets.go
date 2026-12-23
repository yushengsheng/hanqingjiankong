package provider

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// SpotTicker is a rolling 24-hour statistic, never an input to alert evaluation.
type SpotTicker struct {
	Symbol string  `json:"symbol"`
	Price  float64 `json:"price"`
	Change float64 `json:"change"`
	High   float64 `json:"high"`
	Low    float64 `json:"low"`
	Volume float64 `json:"volume"` // Turnover in USDT.
	Amount float64 `json:"amount"` // Trading volume in units of the base asset.
}

func (b *Binance) publicSpot(ctx context.Context, path string, query url.Values, out any) error {
	base := strings.TrimRight(b.baseURL, "/")
	if base != "https://api.binance.com" {
		return getJSON(ctx, b.client, base, path, query, out)
	}
	// Reserve part of the request budget for the public data host. Never
	// retry HTTP rejections (including rate limits) or a custom deployment.
	ctx, cancel := context.WithTimeout(ctx, b.client.Timeout)
	defer cancel()
	primary, stop := context.WithTimeout(ctx, b.client.Timeout/2)
	err := getJSON(primary, b.client, base, path, query, out)
	stop()
	if ctx.Err() == nil && (errors.Is(err, errMarketRequest) || errors.Is(err, context.DeadlineExceeded)) {
		return getJSON(ctx, b.client, "https://data-api.binance.vision", path, query, out)
	}
	return err
}

func (b *Binance) SpotMarkets(ctx context.Context) ([]SpotTicker, error) {
	var rows []struct {
		Symbol, Status                string
		LastPrice, PriceChangePercent json.Number
		HighPrice, LowPrice           json.Number
		QuoteVolume, Volume           json.Number
	}
	// Binance filters trading status at the exchange. The response normally
	// omits status; also respect it when a compatible provider includes it.
	query := url.Values{"symbolStatus": {"TRADING"}}
	if err := b.publicSpot(ctx, "/api/v3/ticker/24hr", query, &rows); err != nil {
		return nil, err
	}
	items := make([]SpotTicker, 0, len(rows)/2)
	seen := make(map[string]bool, len(rows)/2)
	for _, row := range rows {
		if (row.Status != "" && row.Status != "TRADING") || !spotUSDT(row.Symbol) || seen[row.Symbol] {
			continue
		}
		price, priceErr := row.LastPrice.Float64()
		high, highErr := row.HighPrice.Float64()
		low, lowErr := row.LowPrice.Float64()
		change, changeErr := row.PriceChangePercent.Float64()
		volume, volumeErr := row.QuoteVolume.Float64()
		amount, amountErr := row.Volume.Float64()
		if priceErr != nil || highErr != nil || lowErr != nil || changeErr != nil || volumeErr != nil || amountErr != nil ||
			!validPrice(price) || !validPrice(low) || !validPrice(high) || low > price || high < price ||
			math.IsNaN(change) || math.IsInf(change, 0) || volume < 0 || amount < 0 {
			continue
		}
		seen[row.Symbol] = true
		items = append(items, SpotTicker{Symbol: row.Symbol, Price: price, High: high, Low: low, Change: change, Volume: volume, Amount: amount})
	}
	if len(items) == 0 {
		return nil, errResponse
	}
	return items, nil
}

// The exchange also lists non-ASCII symbols. Displaying them does not change
// the narrower symbol contract for monitor configurations.
func spotUSDT(symbol string) bool {
	base, ok := strings.CutSuffix(symbol, "USDT")
	if !ok || base == "" || len(symbol) > 128 {
		return false
	}
	for _, r := range base {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '.' && r != '-' {
			return false
		}
	}
	return true
}

// SpotHourly returns up to 169 consecutive, fully closed hourly candles. New
// listings may have less than a week of history. A gap is not a zero return.
func (b *Binance) SpotHourly(ctx context.Context, symbol string, now time.Time) ([]float64, error) {
	if !spotUSDT(symbol) {
		return nil, errResponse
	}
	query, end := hourlyQuery(symbol, now)
	bars := make([]json.RawMessage, 0, hourlyLimit)
	if err := b.publicSpot(ctx, "/api/v3/klines", query, &bars); err != nil {
		return nil, err
	}
	return b.hourlyPrices(bars, end)
}

const hourlyLimit = 7*24 + 1

func hourlyQuery(pair string, now time.Time) (url.Values, int64) {
	end := now.UTC().Truncate(time.Hour).UnixMilli() - 1
	return url.Values{"symbol": {pair}, "interval": {"1h"}, "limit": {strconv.Itoa(hourlyLimit)}, "endTime": {strconv.FormatInt(end, 10)}}, end
}

func (b *binanceTrades) hourlyPrices(bars []json.RawMessage, end int64) ([]float64, error) {
	if len(bars) == 0 || len(bars) > hourlyLimit {
		return nil, errResponse
	}
	prices := make([]float64, len(bars))
	var bar kline
	for i, row := range bars {
		open, close, ok := bar.read(row)
		var price json.Number
		if !ok || json.Unmarshal(bar[4], &price) != nil {
			return nil, errResponse
		}
		value, err := price.Float64()
		expected := end - int64(len(bars)-1-i)*time.Hour.Milliseconds()
		if close != expected || open != expected-time.Hour.Milliseconds()+1 || err != nil || !validPrice(value) || (b.checkOHLC && !bar.validOHLC(value)) {
			return nil, errResponse
		}
		prices[i] = value
	}
	return prices, nil
}
