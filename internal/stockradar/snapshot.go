package stockradar

import (
	"bytes"
	"context"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

const (
	snapshotEndpoint  = "https://api.binance.com/sapi/v1/equity/market/quote"
	snapshotPace      = 150 * time.Millisecond // one serial read, at most ~400 IP weight/minute
	snapshotRefresh   = 12 * time.Minute
	snapshotMissRetry = 30 * time.Minute
)

var (
	errSnapshot     = errors.New("Binance Stocks quote snapshot request failed")
	errSnapshotKey  = errors.New("Binance Stocks quote snapshot rejected its API key")
	errSnapshotRate = errors.New("Binance Stocks quote snapshots temporarily rate limited")
	snapshotClient  = &http.Client{
		Transport:     &http.Transport{TLSHandshakeTimeout: 4 * time.Second, IdleConnTimeout: 30 * time.Second, MaxIdleConns: 1, MaxConnsPerHost: 1},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Timeout:       5 * time.Second,
	}
)

type snapshotTarget struct {
	symbol     string
	entry      *entry
	quoteAfter int64
}

type snapshotResult struct {
	target snapshotTarget
	bid    bidPoint
	err    error
}

func readSnapshot(ctx context.Context, endpoint, key, symbol string) (bidPoint, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return bidPoint{}, errSnapshot
	}
	req.URL.RawQuery = url.Values{"symbol": {symbol}}.Encode()
	req.Header.Set("X-MBX-APIKEY", key)
	req.Header.Set("Accept", "application/json")
	r, err := snapshotClient.Do(req)
	if err != nil {
		return bidPoint{}, errSnapshot
	}
	defer r.Body.Close()
	if r.StatusCode == http.StatusTooManyRequests || r.StatusCode == http.StatusTeapot {
		return bidPoint{}, &catalogRateLimit{retryAfter(r)}
	}
	if r.StatusCode == http.StatusUnauthorized || r.StatusCode == http.StatusForbidden {
		return bidPoint{}, errSnapshotKey
	}
	const limit = 8 << 10
	body, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil || len(body) > limit {
		return bidPoint{}, errSnapshot
	}
	if r.StatusCode == http.StatusBadRequest {
		var fail struct {
			Code int `json:"code"`
		}
		if jsonv2.Unmarshal(body, &fail) == nil && (fail.Code == -2014 || fail.Code == -2015) {
			return bidPoint{}, errSnapshotKey
		}
	}
	if r.StatusCode != http.StatusOK {
		return bidPoint{}, errSnapshot
	}
	if len(bytes.TrimSpace(body)) == 0 {
		return bidPoint{}, nil
	}
	var v struct {
		Symbol string `json:"symbol"`
		Bid    string `json:"bidPrice"`
		Ask    string `json:"askPrice"`
	}
	if jsonv2.Unmarshal(body, &v) != nil || v.Symbol != symbol {
		return bidPoint{}, errSnapshot
	}
	bid, bErr := strconv.ParseFloat(v.Bid, 64)
	ask, aErr := strconv.ParseFloat(v.Ask, 64)
	if bErr != nil || aErr != nil || !priceOK(bid) || !priceOK(ask) || bid > ask {
		return bidPoint{}, errSnapshot
	}
	return bidPoint{time.Now().UnixMilli(), bid}, nil
}

// Called by the single REST scheduler; browser requests only read the cache.
func (s *Scanner) nextSnapshotTarget(now time.Time) snapshotTarget {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := len(s.symbols)
	for range n {
		i := s.snapshotCursor % n
		s.snapshotCursor = (i + 1) % n
		symbol := s.symbols[i]
		e := s.entries[symbol]
		ms := now.UnixMilli()
		if ms < e.Listed || (e.Delisted != 0 && ms >= e.Delisted) || e.liveBid(ms) || now.Before(e.nextSnapshot) {
			continue
		}
		return snapshotTarget{symbol, e, e.quoteAfter}
	}
	return snapshotTarget{}
}

func (s *Scanner) applySnapshot(v snapshotResult, now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[v.target.symbol]
	if e == nil || e != v.target.entry || e.quoteAfter != v.target.quoteAfter || (e.Delisted != 0 && now.UnixMilli() >= e.Delisted) {
		return
	}
	if v.err != nil {
		var limited *catalogRateLimit
		s.snapshotError = v.err.Error()
		if errors.As(v.err, &limited) {
			s.snapshotError = errSnapshotRate.Error()
		}
		e.nextSnapshot = now.Add(snapshotRefresh)
		return
	}
	s.snapshotError = ""
	if v.bid.At == 0 {
		e.snapshotGone = true
		e.nextSnapshot = now.Add(snapshotMissRetry)
		return
	}
	if v.bid.At >= e.Listed && v.bid.At > e.quoteAfter && v.bid.At > e.snapshot.At {
		e.snapshot, e.snapshotGone = v.bid, false
	}
	e.nextSnapshot = now.Add(snapshotRefresh)
}

func maxTime(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
