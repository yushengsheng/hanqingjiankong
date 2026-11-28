package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"marketwatch/internal/model"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// BinanceEquity reads public USDT stock/ETF perpetual actual trades, not spot or mark prices.
type BinanceEquity struct {
	baseURL string
	client  *http.Client
	mu      sync.Mutex
	symbols map[string]string
	expires time.Time
}

func NewBinanceEquity(baseURL string, client *http.Client) *BinanceEquity {
	return &BinanceEquity{baseURL: baseURL, client: noRedirectClient(client)}
}
func (b *BinanceEquity) resolve(ctx context.Context, symbol string) (string, error) {
	if !validSymbol(symbol) {
		return "", errResponse
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if !time.Now().Before(b.expires) {
		var info struct {
			Symbols []struct {
				Symbol, Pair, BaseAsset, QuoteAsset, MarginAsset, Status, ContractType, UnderlyingType string
				UnderlyingSubType                                                                      []string
			}
		}
		if err := b.metadataJSON(ctx, &info); err != nil {
			return "", err
		}
		if len(info.Symbols) == 0 || len(info.Symbols) > 1000 {
			return "", errResponse
		}
		next := make(map[string]string)
		seen := make(map[string]bool)
		for _, s := range info.Symbols {
			if s.Symbol == "" || s.Pair == "" || s.BaseAsset == "" || s.QuoteAsset == "" || s.MarginAsset == "" || s.Status == "" || s.ContractType == "" || s.UnderlyingType == "" {
				return "", errResponse
			}
			if seen[s.Symbol] {
				return "", errResponse
			}
			seen[s.Symbol] = true
			tradfi := false
			for _, kind := range s.UnderlyingSubType {
				if kind == "TradFi" {
					tradfi = true
				}
			}
			if s.Status != "TRADING" || s.ContractType != "TRADIFI_PERPETUAL" || s.UnderlyingType != "EQUITY" || s.QuoteAsset != "USDT" || s.MarginAsset != "USDT" || !tradfi {
				continue
			}
			if !validSymbol(s.BaseAsset) || !validSymbol(s.Symbol) || s.Symbol != s.BaseAsset+"USDT" || s.Pair != s.Symbol {
				return "", errResponse
			}
			next[s.Symbol] = s.BaseAsset
		}
		b.symbols = next
		b.expires = time.Now().Add(5 * time.Minute)
	}
	if _, ok := b.symbols[symbol]; ok {
		return symbol, nil
	}
	for pair, base := range b.symbols {
		if base == symbol {
			return pair, nil
		}
	}
	return "", errResponse
}

// metadataJSON alone allows 4 MiB: live exchangeInfo is larger than the shared 1 MiB quote limit.
func (b *BinanceEquity) metadataJSON(ctx context.Context, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(b.baseURL, "/")+"/fapi/v1/exchangeInfo", nil)
	if err != nil {
		return errors.New("invalid market request")
	}
	resp, err := b.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("market request failed: %w", ctx.Err())
		}
		return errors.New("market request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp.StatusCode)
	}
	const limit = 4 << 20
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("market response failed: %w", ctx.Err())
		}
		return errResponse
	}
	if len(body) > limit || json.Unmarshal(body, out) != nil {
		return errResponse
	}
	return nil
}

func (b *BinanceEquity) Latest(ctx context.Context, symbol string) (model.Quote, error) {
	resolved, err := b.resolve(ctx, symbol)
	if err != nil {
		return model.Quote{}, err
	}
	var trades []struct {
		Price float64 `json:"p,string"`
		Time  int64   `json:"T"`
	}
	if err := getJSON(ctx, b.client, b.baseURL, "/fapi/v1/aggTrades", url.Values{"symbol": {resolved}, "limit": {"1"}}, nil, &trades); err != nil {
		return model.Quote{}, err
	}
	if len(trades) != 1 || !validPrice(trades[0].Price) || !validTime(time.UnixMilli(trades[0].Time)) {
		return model.Quote{}, errResponse
	}
	return model.Quote{Market: "alpaca", Symbol: symbol, Feed: "binance-equity-perp-last", Price: trades[0].Price, Time: time.UnixMilli(trades[0].Time).UTC()}, nil
}
func (b *BinanceEquity) Anchor(ctx context.Context, symbol string, target time.Time, tolerance time.Duration) (model.Quote, error) {
	if !validRange(target, tolerance) {
		return model.Quote{}, errResponse
	}
	resolved, err := b.resolve(ctx, symbol)
	if err != nil {
		return model.Quote{}, err
	}
	var bars [][]json.RawMessage
	query := url.Values{"symbol": {resolved}, "interval": {"1m"}, "endTime": {strconv.FormatInt(target.UnixMilli(), 10)}, "limit": {"2"}}
	if err := getJSON(ctx, b.client, b.baseURL, "/fapi/v1/klines", query, nil, &bars); err != nil {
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
		var open, close int64
		var text string
		if json.Unmarshal(bar[0], &open) != nil || json.Unmarshal(bar[6], &close) != nil || json.Unmarshal(bar[4], &text) != nil {
			return model.Quote{}, errResponse
		}
		timestamp := time.UnixMilli(close).UTC()
		price, err := strconv.ParseFloat(text, 64)
		if !validTime(time.UnixMilli(open)) || open%60000 != 0 || close-open != 59999 || err != nil || !validPrice(price) || !validTime(timestamp) {
			return model.Quote{}, errResponse
		}
		var ohlc [4]float64
		for i := range ohlc {
			var s string
			if json.Unmarshal(bar[i+1], &s) != nil {
				return model.Quote{}, errResponse
			}
			v, e := strconv.ParseFloat(s, 64)
			if e != nil || !validPrice(v) {
				return model.Quote{}, errResponse
			}
			ohlc[i] = v
		}
		if ohlc[1] < ohlc[0] || ohlc[1] < ohlc[3] || ohlc[2] > ohlc[0] || ohlc[2] > ohlc[3] || ohlc[1] < ohlc[2] {
			return model.Quote{}, errResponse
		}
		if !timestamp.After(target) && target.Sub(timestamp) <= tolerance && timestamp.After(best.Time) {
			best = model.Quote{Market: "alpaca", Symbol: symbol, Feed: "binance-equity-perp-last", Price: price, Time: timestamp}
		}
	}
	if best.Time.IsZero() {
		return model.Quote{}, ErrNoHistory
	}
	return best, nil
}
