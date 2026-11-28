package extreme

import (
	"bytes"
	"context"
	"encoding/json/jsontext"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	spotExchangeInfoURL = "https://data-api.binance.vision/api/v3/exchangeInfo?permissions=SPOT&showPermissionSets=false"
	spotMetadataTimeout = 12 * time.Second
	spotMetadataMaxSize = 16 << 20
	spotCatalogMaxRows  = 10000
	spotRefreshInterval = time.Hour
	spotTickerClockSkew = 5 * time.Second
)

// SpotDirectoryItem uses the literal Binance identity. Price, when present,
// is the ticker's last price in QuoteAsset; QuoteTime is its statistics close
// time, not the timestamp of the last individual trade.
type SpotDirectoryItem struct {
	Symbol     string  `json:"symbol"`
	BaseAsset  string  `json:"base_asset"`
	QuoteAsset string  `json:"quote_asset"`
	State      string  `json:"state"`
	Price      float64 `json:"price,omitempty"`
	QuoteTime  string  `json:"quote_time,omitempty"`
}

type SpotDirectoryView struct {
	Total             int                 `json:"total"`
	Items             []SpotDirectoryItem `json:"items"`
	CatalogAt         string              `json:"catalog_at,omitempty"`
	CatalogError      string              `json:"catalog_error,omitempty"`
	CatalogGeneration uint64              `json:"catalog_generation,omitempty"`
}

type spotPair struct {
	Symbol     string
	BaseAsset  string
	QuoteAsset string
}

type spotDirectoryIdentity struct {
	spotPair
	afterMS int64 // E and C must both be strictly newer after a change or re-add.
}

type spotDirectoryQuote struct {
	price            float64
	eventMS, closeMS int64
	epoch            uint64
}

// SpotDirectory is independent of the USDT ranking, sampling and alert maps.
type SpotDirectory struct {
	client            *http.Client
	mu                sync.RWMutex
	pairs             []spotPair
	index             map[string]spotDirectoryIdentity
	quotes            map[string]spotDirectoryQuote
	connected         bool
	epoch             uint64
	catalogAt         string
	catalogError      string
	catalogGeneration uint64
}

// NewSpotDirectory constructs an inert, read-only directory. A custom HTTP
// client is useful for loopback fixtures; the request URL cannot be overridden.
func NewSpotDirectory(client *http.Client) *SpotDirectory {
	c := http.Client{Timeout: spotMetadataTimeout}
	if client != nil {
		c.Transport = client.Transport
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &SpotDirectory{client: &c, quotes: make(map[string]spotDirectoryQuote)}
}

// Run is the single, root-lifetime refresh worker, independent of scanner
// replacement. Read requests never start or wake it.
func (d *SpotDirectory) Run(ctx context.Context, enabled func() bool, changed <-chan struct{}) {
	var next time.Time
	for ctx.Err() == nil {
		if !enabled() {
			select {
			case <-ctx.Done():
				return
			case <-changed:
				continue
			}
		}
		if remaining := time.Until(next); remaining > 0 {
			timer := time.NewTimer(remaining)
			select {
			case <-ctx.Done():
			case <-changed:
			case <-timer.C:
			}
			timer.Stop()
			continue
		}
		err := d.refresh(ctx)
		now := time.Now()
		next = now.Add(spotRefreshDelay(err, now))
	}
}

type spotMetadataHTTPError struct {
	status     int
	retryAfter string
}

func (e *spotMetadataHTTPError) Error() string {
	return fmt.Sprintf("Binance Spot exchangeInfo HTTP %d", e.status)
}

func spotRefreshDelay(err error, now time.Time) time.Duration {
	var upstream *spotMetadataHTTPError
	if !errors.As(err, &upstream) || (upstream.status != http.StatusTooManyRequests && upstream.status != http.StatusTeapot) {
		return spotRefreshInterval
	}
	if seconds, err := strconv.ParseUint(upstream.retryAfter, 10, 64); err == nil {
		const maxDelay = time.Duration(1<<63 - 1)
		return max(spotRefreshInterval, time.Duration(min(seconds, uint64(maxDelay/time.Second)))*time.Second)
	}
	if at, err := http.ParseTime(upstream.retryAfter); err == nil {
		return max(spotRefreshInterval, at.Sub(now))
	}
	return spotRefreshInterval
}

func (d *SpotDirectory) refresh(ctx context.Context) error {
	pairs, err := d.fetch(ctx)
	d.mu.Lock()
	defer d.mu.Unlock()
	if err != nil {
		if ctx.Err() == nil {
			d.catalogError = err.Error()
		}
		return err
	}
	now := time.Now()
	// A pre-transition provider timestamp can be ahead of our wall clock
	// by the same skew allowed on ingest. Reject that ambiguous interval.
	boundary := now.Add(spotTickerClockSkew).UnixMilli()
	index := make(map[string]spotDirectoryIdentity, len(pairs))
	for _, pair := range pairs {
		old, existed := d.index[pair.Symbol]
		after := old.afterMS
		// After bootstrap, treat every newly present symbol as a possible
		// re-add. This also covers long absences without retaining tombstones.
		if d.catalogGeneration != 0 && (!existed || old.spotPair != pair) {
			after = max(after, boundary)
		}
		index[pair.Symbol] = spotDirectoryIdentity{spotPair: pair, afterMS: after}
	}
	for symbol := range d.quotes {
		if pair, ok := index[symbol]; !ok || pair.spotPair != d.index[symbol].spotPair {
			delete(d.quotes, symbol)
		}
	}
	d.pairs, d.index = pairs, index
	d.catalogAt = now.UTC().Format(time.RFC3339Nano)
	d.catalogError = ""
	d.catalogGeneration++
	return nil
}

func (d *SpotDirectory) fetch(ctx context.Context) ([]spotPair, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, spotExchangeInfoURL, nil)
	if err != nil {
		return nil, err
	}
	res, err := d.client.Do(req)
	if err != nil {
		return nil, errors.New("Binance Spot exchangeInfo request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, &spotMetadataHTTPError{status: res.StatusCode, retryAfter: res.Header.Get("Retry-After")}
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, spotMetadataMaxSize+1))
	if err != nil || len(body) > spotMetadataMaxSize || !utf8.Valid(body) {
		return nil, errors.New("Binance Spot exchangeInfo unreadable or oversized")
	}
	return decodeSpotExchangeInfo(body)
}

var errSpotCatalogInvalid = errors.New("invalid Binance Spot exchangeInfo catalog")

func decodeSpotExchangeInfo(body []byte) ([]spotPair, error) {
	// Use the bounded HTTP buffer directly. Only the fields we consume need
	// duplicate-key bookkeeping; skipped subtrees still get syntax/UTF-8 checks.
	dec := jsontext.NewDecoder(bytes.NewBuffer(body), jsontext.AllowDuplicateNames(true))
	if !spotReadKind(dec, '{') {
		return nil, errSpotCatalogInvalid
	}
	var pairs []spotPair
	gotSymbols := false
	for dec.PeekKind() != '}' {
		key, err := dec.ReadToken()
		if err != nil || key.Kind() != '"' {
			return nil, errSpotCatalogInvalid
		}
		name := key.String()
		if name != "symbols" {
			if strings.EqualFold(name, "symbols") || dec.SkipValue() != nil {
				return nil, errSpotCatalogInvalid
			}
			continue
		}
		if gotSymbols {
			return nil, errSpotCatalogInvalid
		}
		gotSymbols = true
		pairs, err = decodeSpotPairs(dec)
		if err != nil {
			return nil, err
		}
	}
	if !spotReadKind(dec, '}') || len(pairs) == 0 {
		return nil, errSpotCatalogInvalid
	}
	if _, err := dec.ReadToken(); err != io.EOF {
		return nil, errSpotCatalogInvalid
	}
	sort.Slice(pairs, func(i, j int) bool { return pairs[i].Symbol < pairs[j].Symbol })
	return pairs, nil
}

func spotReadKind(dec *jsontext.Decoder, kind jsontext.Kind) bool {
	tok, err := dec.ReadToken()
	return err == nil && tok.Kind() == kind
}

func decodeSpotPairs(dec *jsontext.Decoder) ([]spotPair, error) {
	if !spotReadKind(dec, '[') {
		return nil, errSpotCatalogInvalid
	}
	var pairs []spotPair
	seen := make(map[string]struct{})
	for dec.PeekKind() != ']' {
		if len(seen) >= spotCatalogMaxRows {
			return nil, errors.New("Binance Spot exchangeInfo exceeds catalog row limit")
		}
		pair, active, err := decodeSpotPair(dec)
		if err != nil {
			return nil, err
		}
		if _, ok := seen[pair.Symbol]; ok {
			return nil, errSpotCatalogInvalid
		}
		seen[pair.Symbol] = struct{}{}
		if active {
			pairs = append(pairs, pair)
		}
	}
	if !spotReadKind(dec, ']') {
		return nil, errSpotCatalogInvalid
	}
	return pairs, nil
}

func decodeSpotPair(dec *jsontext.Decoder) (spotPair, bool, error) {
	if !spotReadKind(dec, '{') {
		return spotPair{}, false, errSpotCatalogInvalid
	}
	var pair spotPair
	var status string
	var allowed, gotAllowed bool
	for dec.PeekKind() != '}' {
		key, err := dec.ReadToken()
		if err != nil || key.Kind() != '"' {
			return spotPair{}, false, errSpotCatalogInvalid
		}
		name := key.String()
		var dst *string
		switch name {
		case "symbol":
			dst = &pair.Symbol
		case "baseAsset":
			dst = &pair.BaseAsset
		case "quoteAsset":
			dst = &pair.QuoteAsset
		case "status":
			dst = &status
		case "isSpotTradingAllowed":
			if gotAllowed {
				return spotPair{}, false, errSpotCatalogInvalid
			}
			value, err := dec.ReadToken()
			if err != nil || value.Kind() != 't' && value.Kind() != 'f' {
				return spotPair{}, false, errSpotCatalogInvalid
			}
			allowed, gotAllowed = value.Kind() == 't', true
			continue
		default:
			for _, known := range [...]string{"symbol", "baseAsset", "quoteAsset", "status", "isSpotTradingAllowed"} {
				if strings.EqualFold(name, known) {
					return spotPair{}, false, errSpotCatalogInvalid
				}
			}
			if dec.SkipValue() != nil {
				return spotPair{}, false, errSpotCatalogInvalid
			}
			continue
		}
		value, err := dec.ReadToken()
		if *dst != "" || err != nil || value.Kind() != '"' {
			return spotPair{}, false, errSpotCatalogInvalid
		}
		*dst = value.String()
		if !validSpotCatalogCode(*dst) {
			return spotPair{}, false, errSpotCatalogInvalid
		}
	}
	if !spotReadKind(dec, '}') || pair.Symbol == "" || pair.BaseAsset == "" || pair.QuoteAsset == "" || !gotAllowed {
		return spotPair{}, false, errSpotCatalogInvalid
	}
	switch status {
	case "TRADING":
		return pair, allowed, nil
	case "END_OF_DAY", "HALT", "BREAK", "CANCEL_ONLY":
		return pair, false, nil
	default:
		return spotPair{}, false, errSpotCatalogInvalid
	}
}

func validSpotCatalogCode(value string) bool {
	if value == "" || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if r == utf8.RuneError || unicode.IsSpace(r) || !unicode.IsGraphic(r) {
			return false
		}
	}
	return true
}

func (d *SpotDirectory) setConnected(connected bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.connected != connected {
		d.epoch++
		d.connected = connected
	}
}

func (d *SpotDirectory) ingest(items []rawTickerItem, now time.Time) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.connected || len(d.index) == 0 {
		return
	}
	future := now.Add(spotTickerClockSkew).UnixMilli()
	for _, item := range items {
		if item.Event != "1dTicker" || item.EventTime <= 0 || item.CloseTime <= 0 ||
			item.CloseTime > future || item.EventTime > future || item.CloseTime > item.EventTime+spotTickerClockSkew.Milliseconds() {
			continue
		}
		if identity, ok := d.index[item.Symbol]; !ok || item.EventTime <= identity.afterMS || item.CloseTime <= identity.afterMS {
			continue
		}
		old := d.quotes[item.Symbol]
		if item.EventTime <= old.eventMS || item.CloseTime <= old.closeMS {
			continue
		}
		price, err := strconv.ParseFloat(item.Close, 64)
		if err != nil || !finite(price) || price <= 0 {
			continue
		}
		d.quotes[item.Symbol] = spotDirectoryQuote{price: price, eventMS: item.EventTime, closeMS: item.CloseTime, epoch: d.epoch}
	}
}

func (d *SpotDirectory) List(search string, offset, limit int) SpotDirectoryView {
	search = strings.ToUpper(strings.TrimSpace(search))
	offset = max(0, min(offset, 100000))
	limit = min(max(limit, 1), 200)
	d.mu.RLock()
	defer d.mu.RUnlock()
	now := time.Now()
	view := SpotDirectoryView{Items: make([]SpotDirectoryItem, 0, min(limit, len(d.pairs))), CatalogAt: d.catalogAt, CatalogError: d.catalogError, CatalogGeneration: d.catalogGeneration}
	for _, pair := range d.pairs {
		if search != "" && !strings.Contains(strings.ToUpper(pair.Symbol), search) {
			continue
		}
		view.Total++
		if view.Total <= offset || len(view.Items) >= limit {
			continue
		}
		item := SpotDirectoryItem{Symbol: pair.Symbol, BaseAsset: pair.BaseAsset, QuoteAsset: pair.QuoteAsset, State: "unavailable"}
		if quote, ok := d.quotes[pair.Symbol]; ok {
			at := time.UnixMilli(quote.closeMS).UTC()
			item.Price, item.QuoteTime, item.State = quote.price, at.Format(time.RFC3339Nano), "historical"
			if age := now.Sub(at); d.connected && quote.epoch == d.epoch && age >= -spotTickerClockSkew && age <= 120*time.Second {
				item.State = "fresh"
			}
		}
		view.Items = append(view.Items, item)
	}
	return view
}
