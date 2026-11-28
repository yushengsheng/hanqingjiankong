package stockradar

import (
	"context"
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"math/rand/v2"
	"net"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

// A successful subscription owns one link for its lifetime. active is
// protected by Scanner.mu, including reads by quote eligibility checks.
type bidStream struct{ active bool }

const (
	bidShardSize    = 512 // Local budget, not a published exchange limit.
	bidRPCBatch     = 128 // Some gateways delayed large subscribe RPCs.
	bidRPCInterval  = 350 * time.Millisecond
	bidDialInterval = 750 * time.Millisecond
)

var nextBidRequestID atomic.Uint64

func (s *Scanner) runBidStreams(ctx context.Context, endpoint string, symbols []string) {
	var workers sync.WaitGroup
	defer workers.Wait()
	// The directory enforces maxSymbols. Bound the number of sockets even
	// if a caller supplies a longer slice in the future.
	for shard := range slices.Chunk(symbols[:min(len(symbols), maxSymbols)], bidShardSize) {
		if ctx.Err() != nil {
			break
		}
		params := make([]string, len(shard))
		members := make(map[string]struct{}, len(shard))
		for i, symbol := range shard {
			params[i] = symbol + "@quote"
			members[symbol] = struct{}{}
		}
		workers.Go(func() { s.runBidShard(ctx, endpoint, params, members) })
		if !waitBidDelay(ctx, bidDialInterval) {
			return
		}
	}
	<-ctx.Done()
}

func waitBidDelay(ctx context.Context, delay time.Duration) bool {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
		return ctx.Err() == nil
	case <-ctx.Done():
		return false
	}
}

func (s *Scanner) runBidShard(ctx context.Context, endpoint string, params []string, members map[string]struct{}) {
	const (
		initialBackoff = time.Second
		maxBackoff     = 30 * time.Second
	)
	backoff := initialBackoff
	for ctx.Err() == nil {
		started := time.Now()
		s.readBidShard(ctx, endpoint, params, members, 90*time.Second)
		// A stable connection clears the backoff. An ACK followed by a
		// quick disconnect does not, or an outage can cause rapid churn.
		if time.Since(started) >= time.Minute {
			backoff = initialBackoff
		}
		jitter := rand.N(backoff / 4)
		if !waitBidDelay(ctx, backoff+jitter) {
			return
		}
		backoff = min(maxBackoff, 2*backoff)
	}
}

func (s *Scanner) readBidShard(ctx context.Context, endpoint string, params []string, members map[string]struct{}, idleTimeout time.Duration) {
	const (
		writeTimeout = 5 * time.Second
		ackTimeout   = 8 * time.Second
	)
	// Gorilla handles handshake deadlines but not cancellation while waiting
	// for upgrade bytes. Keep the same cancellation hook through all reads.
	closed := make(chan struct{})
	var stopClose func() bool
	d := websocket.Dialer{
		HandshakeTimeout: 8 * time.Second,
		NetDialContext: func(dialCtx context.Context, network, address string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(dialCtx, network, address)
			if err == nil {
				stopClose = context.AfterFunc(ctx, func() { defer close(closed); _ = conn.Close() })
			}
			return conn, err
		},
	}
	c, resp, err := d.DialContext(ctx, endpoint, nil)
	defer func() {
		if stopClose != nil && !stopClose() {
			<-closed
		}
	}()
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		return
	}
	defer c.Close()
	c.SetReadLimit(64 << 10)
	refresh := func() error { return c.SetReadDeadline(time.Now().Add(idleTimeout)) }
	// Preserve the fixed ACK deadline until a matching successful response.
	// Only the reader and its control-frame handlers access acknowledged.
	acknowledged := false
	c.SetPingHandler(func(payload string) error {
		if acknowledged {
			if err := refresh(); err != nil {
				return err
			}
		}
		return c.WriteControl(websocket.PongMessage, []byte(payload), time.Now().Add(writeTimeout))
	})
	for offset := 0; offset < len(params); offset += bidRPCBatch {
		end := min(offset+bidRPCBatch, len(params))
		if !subscribeBids(ctx, c, params[offset:end], writeTimeout, ackTimeout) {
			return
		}
		// Wait between control messages, not after the final acknowledgement.
		if end < len(params) && !waitBidDelay(ctx, bidRPCInterval) {
			return
		}
	}

	if refresh() != nil {
		return
	}
	acknowledged = true
	c.SetPongHandler(func(string) error { return refresh() })
	link := &bidStream{}
	s.mu.Lock()
	if ctx.Err() != nil {
		s.mu.Unlock()
		return
	}
	link.active = true
	s.bidConnections++
	s.bidSubscribed += len(params)
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		link.active = false
		s.bidConnections--
		s.bidSubscribed -= len(params)
		s.mu.Unlock()
	}()

	for ctx.Err() == nil {
		kind, raw, err := c.ReadMessage()
		if err != nil || refresh() != nil {
			return
		}
		if ctx.Err() != nil || kind != websocket.TextMessage {
			continue
		}
		if symbol, bid, sourceMS, ok := decodeBidQuote(raw, members); ok {
			s.ingestBid(symbol, bid, sourceMS, link, time.Now())
		}
	}
}

func subscribeBids(ctx context.Context, c *websocket.Conn, params []string, writeTimeout, ackTimeout time.Duration) bool {
	req := struct {
		Method string   `json:"method"`
		Params []string `json:"params"`
		ID     uint64   `json:"id"`
	}{"SUBSCRIBE", params, nextBidRequestID.Add(1)}
	if c.SetWriteDeadline(time.Now().Add(writeTimeout)) != nil || c.WriteJSON(req) != nil || c.SetReadDeadline(time.Now().Add(ackTimeout)) != nil {
		return false
	}
	for ctx.Err() == nil {
		kind, raw, err := c.ReadMessage()
		if err != nil {
			return false
		}
		if kind == websocket.TextMessage {
			accepted, rejected := bidSubscriptionACK(raw, req.ID)
			if rejected {
				return false
			}
			if accepted {
				return true
			}
		}
	}
	return false
}

func decodeBidQuote(raw []byte, members map[string]struct{}) (symbol string, bid float64, sourceMS int64, ok bool) {
	var quote struct {
		Event  string `json:"e"`
		Symbol string `json:"s"`
		Bid    string `json:"bp"`
		Ask    string `json:"ap"`
		Time   int64  `json:"T"`
	}
	// v2 matches exact names (e/E, T/t) and rejects duplicate object keys,
	// including escaped spellings of the same key.
	if jsonv2.Unmarshal(raw, &quote) != nil || quote.Event != "quote" || quote.Time <= 0 {
		return "", 0, 0, false
	}
	if _, member := members[quote.Symbol]; !member {
		return "", 0, 0, false
	}
	bid, bidErr := strconv.ParseFloat(quote.Bid, 64)
	ask, askErr := strconv.ParseFloat(quote.Ask, 64)
	if bidErr != nil || askErr != nil || !priceOK(bid) || !priceOK(ask) || ask < bid {
		return "", 0, 0, false
	}
	return quote.Symbol, bid, quote.Time, true
}

func bidSubscriptionACK(raw []byte, id uint64) (accepted, rejected bool) {
	var ack struct {
		ID     uint64         `json:"id"`
		Result jsontext.Value `json:"result"`
		Code   jsontext.Value `json:"code"`
		Error  jsontext.Value `json:"error"`
		Msg    jsontext.Value `json:"msg"`
	}
	if jsonv2.Unmarshal(raw, &ack, jsonv2.RejectUnknownMembers(true)) != nil || ack.ID != id {
		return false, false
	}
	if ack.Code != nil || ack.Error != nil || ack.Msg != nil {
		return false, true
	}
	return ack.Result.Kind() == 'n', false
}
