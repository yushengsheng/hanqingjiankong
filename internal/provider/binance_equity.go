package provider

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/refresh"
)

// BinanceEquity reads public USDT stock/ETF perpetual actual trades, not spot or mark prices.
type BinanceEquity struct {
	binanceTrades
	gate      refresh.Gate
	published atomic.Pointer[equityCatalogSnapshot]
}

type equityCatalogSnapshot struct {
	pairs   map[string]string // Base asset to validated USDT contract.
	expires time.Time
}

func NewBinanceEquity(baseURL string, client *http.Client) *BinanceEquity {
	return &BinanceEquity{binanceTrades: binanceTrades{
		baseURL: baseURL, client: noRedirectClient(client),
		prefix: "/fapi/v1", market: "alpaca", feed: model.BinanceEquityPerpFeed, checkOHLC: true,
	}}
}

func (b *BinanceEquity) Latest(ctx context.Context, symbol string) (model.Quote, error) {
	pair, err := b.resolve(ctx, symbol)
	if err != nil {
		return model.Quote{}, err
	}
	return b.latest(ctx, symbol, pair)
}

func (b *BinanceEquity) Anchor(ctx context.Context, symbol string, target time.Time, tolerance time.Duration) (model.Quote, error) {
	if !validRange(target, tolerance) {
		return model.Quote{}, errResponse
	}
	pair, err := b.resolve(ctx, symbol)
	if err != nil {
		return model.Quote{}, err
	}
	return b.anchor(ctx, symbol, pair, target, tolerance)
}

// Hourly returns closed trade candles for a listed stock or ETF perpetual.
func (b *BinanceEquity) Hourly(ctx context.Context, symbol string, now time.Time) ([]float64, error) {
	pair, err := b.resolve(ctx, symbol)
	if err != nil {
		return nil, err
	}
	query, end := hourlyQuery(pair, now)
	bars := make([]json.RawMessage, 0, hourlyLimit)
	if err := getJSON(ctx, b.client, b.baseURL, b.prefix+"/klines", query, &bars); err != nil {
		return nil, err
	}
	return b.hourlyPrices(bars, end)
}

func (b *BinanceEquity) resolve(ctx context.Context, symbol string) (string, error) {
	if !validSymbol(symbol) {
		return "", errResponse
	}
	pairs, err := b.catalog(ctx)
	if err != nil {
		return "", err
	}
	// A complete listed pair takes precedence over a ticker ending in USDT.
	if base, ok := strings.CutSuffix(symbol, "USDT"); ok && pairs[base] == symbol {
		return symbol, nil
	}
	if pair, ok := pairs[symbol]; ok {
		return pair, nil
	}
	return "", errResponse
}

// Published catalogs are immutable. Only one caller refreshes a catalog,
// but waiting for that request must respect each caller's own deadline.
func (b *BinanceEquity) catalog(ctx context.Context) (map[string]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if current := b.published.Load(); current != nil && time.Now().Before(current.expires) {
		return current.pairs, nil
	}
	if err := b.gate.Acquire(ctx); err != nil {
		return nil, err
	}
	defer b.gate.Release()
	if current := b.published.Load(); current != nil && time.Now().Before(current.expires) {
		return current.pairs, nil
	}
	next, err := b.tradablePairs(ctx)
	if err == nil {
		b.published.Store(&equityCatalogSnapshot{pairs: next, expires: time.Now().Add(5 * time.Minute)})
	}
	return next, err
}

func (b *BinanceEquity) tradablePairs(ctx context.Context) (map[string]string, error) {
	var info struct {
		Symbols []struct {
			Symbol, Pair, BaseAsset, QuoteAsset, MarginAsset, Status, ContractType, UnderlyingType string
			UnderlyingSubType                                                                      []string
		}
	}
	// Only exchange metadata exceeds the 1 MiB quote response limit.
	const metadataLimit = 4 << 20
	address := strings.TrimRight(b.baseURL, "/") + b.prefix + "/exchangeInfo"
	if err := readJSON(ctx, b.client, address, metadataLimit, &info); err != nil {
		return nil, err
	}
	if len(info.Symbols) == 0 || len(info.Symbols) > 1000 {
		return nil, errResponse
	}
	next := make(map[string]string)
	seen := make(map[string]bool, len(info.Symbols))
	for _, s := range info.Symbols {
		if s.Symbol == "" || s.Pair == "" || s.BaseAsset == "" || s.QuoteAsset == "" ||
			s.MarginAsset == "" || s.Status == "" || s.ContractType == "" || s.UnderlyingType == "" {
			return nil, errResponse
		}
		if seen[s.Symbol] {
			return nil, errResponse
		}
		seen[s.Symbol] = true
		if s.Status != "TRADING" || s.ContractType != "TRADIFI_PERPETUAL" || s.UnderlyingType != "EQUITY" ||
			s.QuoteAsset != "USDT" || s.MarginAsset != "USDT" || !slices.Contains(s.UnderlyingSubType, "TradFi") {
			continue
		}
		if !validSymbol(s.BaseAsset) || !validSymbol(s.Symbol) || s.Symbol != s.BaseAsset+"USDT" || s.Pair != s.Symbol {
			return nil, errResponse
		}
		next[s.BaseAsset] = s.Symbol
	}
	return next, nil
}
