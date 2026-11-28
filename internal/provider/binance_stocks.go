package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"marketwatch/internal/model"
)

type stockState struct {
	phase      string
	phaseTime  time.Time
	status     string
	statusTime time.Time
	quoteEvent int64
}

// BinanceStocks receives public cash-equity BBOs; it never supplies backfilled history.
// Construction is offline. The owner must start Run and cancel/wait for it on shutdown.
type BinanceStocks struct {
	states                        map[string]stockState
	base                          string
	symbols                       map[string]string
	mu                            sync.Mutex
	changed                       chan struct{}
	quotes                        map[string]model.Quote
	running, connected, attempted bool
	active                        map[string]bool
	initErr                       error
}

func NewBinanceStocks(wsBase string, symbols []string) *BinanceStocks {
	b := &BinanceStocks{states: make(map[string]stockState), base: wsBase, symbols: make(map[string]string), quotes: make(map[string]model.Quote), changed: make(chan struct{})}
	if len(symbols) == 0 {
		b.initErr = errors.New("stock stream requires configured symbols")
	}
	if len(symbols) > 100 {
		b.initErr = errors.New("stock stream supports at most 100 symbols")
		return b
	}
	for _, symbol := range symbols {
		if !validSymbol(symbol) || symbol != strings.ToUpper(symbol) {
			b.initErr = errors.New("invalid stock symbol")
			continue
		}
		if _, exists := b.symbols[symbol]; exists {
			b.initErr = errors.New("duplicate stock symbol")
			continue
		}
		b.symbols[symbol] = symbol
	}
	return b
}
func (b *BinanceStocks) notifyLocked() { close(b.changed); b.changed = make(chan struct{}) }
func (b *BinanceStocks) Latest(ctx context.Context, symbol string) (model.Quote, error) {
	if _, ok := b.symbols[symbol]; !ok {
		return model.Quote{}, errResponse
	}
	for {
		if err := ctx.Err(); err != nil {
			return model.Quote{}, err
		}
		b.mu.Lock()
		q := b.quotes[symbol]
		state := b.states[symbol]
		q.Phase = state.phase
		q.TradingStatus = state.status
		active := b.active == nil || b.active[symbol]
		connected, attempted, running, ch := b.connected, b.attempted, b.running, b.changed
		b.mu.Unlock()
		if attempted && (!connected || (!active && !q.Time.IsZero())) {
			return q, ErrStreamDisconnected
		}
		if connected {
			if state.status != "" && state.status != "TRADING_RESUMED" && state.status != "SHORT_SALE_RESTRICTED" {
				return q, ErrMarketHalted
			}
			if state.phase == "C" {
				return q, ErrMarketClosed
			}
			if active && !q.Time.IsZero() {
				if time.Since(q.Time) > 30*time.Second || q.Time.After(time.Now()) {
					return q, errors.New("stock quote is stale")
				}
				return q, nil
			}
		}
		if _, hasDeadline := ctx.Deadline(); !running && !hasDeadline {
			return q, ErrStockWarmingUp
		}
		select {
		case <-ctx.Done():
			return q, ctx.Err()
		case <-ch:
		}
	}
}
func (b *BinanceStocks) Anchor(context.Context, string, time.Time, time.Duration) (model.Quote, error) {
	return model.Quote{}, ErrNoHistory
}
func (b *BinanceStocks) Run(ctx context.Context) error {
	if b.initErr != nil {
		return b.initErr
	}
	base, err := url.Parse(b.base)
	if err != nil || base.Hostname() == "" || base.User != nil || base.RawQuery != "" || base.ForceQuery || base.Fragment != "" || (base.Scheme != "wss" && base.Scheme != "ws") {
		return errors.New("invalid stock websocket URL")
	}
	if base.Scheme == "ws" {
		ip := net.ParseIP(base.Hostname())
		if ip == nil || !ip.IsLoopback() {
			return errors.New("unencrypted stock websocket must use loopback")
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	b.mu.Lock()
	if b.running {
		b.mu.Unlock()
		return errors.New("stock stream is already running")
	}
	b.running = true
	b.notifyLocked()
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.running = false
		b.connected = false
		b.attempted = true
		b.notifyLocked()
		b.mu.Unlock()
	}()
	streams := []string{"price", "calendar"}
	for _, s := range b.symbols {
		streams = append(streams, s+"@quote", s+"@tradingStatus")
	}
	u, err := url.Parse(strings.TrimRight(b.base, "/") + "/stream")
	if err != nil {
		return errResponse
	}
	u.RawQuery = url.Values{"streams": {strings.Join(streams, "/")}}.Encode()
	backoff := 250 * time.Millisecond
	for ctx.Err() == nil {
		b.connect(ctx, u.String())
		b.mu.Lock()
		b.connected = false
		b.attempted = true
		b.active = make(map[string]bool)
		b.notifyLocked()
		b.mu.Unlock()
		if ctx.Err() != nil {
			return ctx.Err()
		}
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		backoff *= 2
		if backoff > 30*time.Second {
			backoff = 30 * time.Second
		}
	}
	return ctx.Err()
}
func (b *BinanceStocks) connect(ctx context.Context, address string) {
	// DialContext does not abort an in-flight HTTP upgrade on cancellation.
	// Capture and close its socket too; wait for the cancellation callback below.
	var socketMu sync.Mutex
	var socket net.Conn
	dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	callbackDone := make(chan struct{})
	stop := context.AfterFunc(dialCtx, func() {
		defer close(callbackDone)
		socketMu.Lock()
		if socket != nil {
			socket.Close()
		}
		socketMu.Unlock()
	})
	d := websocket.Dialer{HandshakeTimeout: 10 * time.Second, NetDialContext: func(c context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(c, network, address)
		if err != nil {
			return nil, err
		}
		socketMu.Lock()
		socket = conn
		if dialCtx.Err() != nil {
			conn.Close()
		}
		socketMu.Unlock()
		return conn, nil
	}}
	c, resp, err := d.DialContext(dialCtx, address, nil)
	if resp != nil && resp.Body != nil {
		resp.Body.Close()
	}
	if !stop() {
		<-callbackDone
	}
	if err != nil {
		return
	}
	defer c.Close()
	closed := make(chan struct{})
	stopRun := context.AfterFunc(ctx, func() { defer close(closed); c.Close() })
	defer func() {
		if !stopRun() {
			<-closed
		}
	}()
	b.mu.Lock()
	b.connected = true
	b.attempted = true
	b.active = make(map[string]bool)
	b.notifyLocked()
	b.mu.Unlock()
	c.SetReadLimit(4 << 20)
	refresh := func() error { return c.SetReadDeadline(time.Now().Add(20 * time.Second)) }
	c.SetPingHandler(func(payload string) error {
		if err := refresh(); err != nil {
			return err
		}
		return c.WriteControl(websocket.PongMessage, []byte(payload), time.Now().Add(5*time.Second))
	})
	c.SetPongHandler(func(string) error { return refresh() })
	if refresh() != nil {
		return
	}
	for {
		_, raw, err := c.ReadMessage()
		if err != nil {
			return
		}
		if refresh() != nil {
			return
		}
		b.receive(raw)
	}
}
func stockPhase(p string) string {
	switch p {
	case "C", "MARKET_CLOSED":
		return "C"
	case "ON", "OVERNIGHT":
		return "ON"
	case "PRE", "PRE_MARKET":
		return "PRE"
	case "O", "MARKET_OPEN":
		return "O"
	case "POST", "POST_MARKET":
		return "POST"
	}
	return ""
}
func (b *BinanceStocks) receiveState(stream string, raw json.RawMessage) bool {
	if stream != "price" && stream != "calendar" && !strings.HasSuffix(stream, "@tradingStatus") {
		return false
	}
	var ev struct {
		Event  string `json:"e"`
		Symbol string `json:"symbol"`
		Status string `json:"status"`
		Time   int64  `json:"time"`
		To     string `json:"to"`
		TS     int64  `json:"ts"`
		Rates  []struct {
			Symbol string `json:"s"`
			Phase  string `json:"mp"`
			Time   int64  `json:"t"`
		} `json:"rates"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.connected {
		return true
	}
	setPhase := func(symbol, phase string, stamp time.Time) {
		state := b.states[symbol]
		if phase != "" && !stamp.Before(state.phaseTime) {
			state.phase = phase
			state.phaseTime = stamp
			b.states[symbol] = state
		}
	}
	switch {
	case stream == "price" && ev.Event == "price":
		for _, r := range ev.Rates {
			if _, ok := b.symbols[r.Symbol]; ok {
				stamp := time.UnixMilli(r.Time)
				if validTime(stamp) && !stamp.After(time.Now()) {
					setPhase(r.Symbol, stockPhase(r.Phase), stamp)
				}
			}
		}
	case stream == "calendar" && ev.Event == "calendar":
		stamp := time.UnixMilli(ev.TS)
		if validTime(stamp) && !stamp.After(time.Now()) {
			for symbol := range b.symbols {
				setPhase(symbol, stockPhase(ev.To), stamp)
			}
		}
	case stream == ev.Symbol+"@tradingStatus" && ev.Event == "tradingStatus":
		if _, ok := b.symbols[ev.Symbol]; ok && ev.Status != "" {
			stamp := time.UnixMilli(ev.Time)
			state := b.states[ev.Symbol]
			if validTime(stamp) && !stamp.Before(state.statusTime) && !(stamp.After(time.Now()) && (ev.Status == "TRADING_RESUMED" || ev.Status == "SHORT_SALE_RESTRICTED")) {
				state.status = ev.Status
				state.statusTime = stamp
				b.states[ev.Symbol] = state
			}
		}
	}
	b.notifyLocked()
	return true
}
func (b *BinanceStocks) receive(raw []byte) {
	var env struct {
		Stream string          `json:"stream"`
		Data   json.RawMessage `json:"data"`
	}
	if json.Unmarshal(raw, &env) != nil {
		return
	}
	if b.receiveState(env.Stream, env.Data) {
		return
	}
	var event struct {
		Event     string `json:"e"`
		EventTime int64  `json:"E"`
		Symbol    string `json:"s"`
		Bid       string `json:"bp"`
		Ask       string `json:"ap"`
		Time      int64  `json:"T"`
	}
	if json.Unmarshal(env.Data, &event) != nil || event.Event != "quote" {
		return
	}
	if _, ok := b.symbols[event.Symbol]; !ok || env.Stream != event.Symbol+"@quote" {
		return
	}
	bid, bidErr := strconv.ParseFloat(event.Bid, 64)
	ask, askErr := strconv.ParseFloat(event.Ask, 64)
	stamp := time.UnixMilli(event.Time).UTC()
	now := time.Now()
	if bidErr != nil || askErr != nil || !validPrice(bid) || !validPrice(ask) || bid > ask || !validTime(stamp) || stamp.After(now) || now.Sub(stamp) > 30*time.Second {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	state := b.states[event.Symbol]
	previous := b.quotes[event.Symbol].Time
	if !b.connected || stamp.Before(previous) || (stamp.Equal(previous) && event.EventTime <= state.quoteEvent) {
		return
	}
	state.quoteEvent = event.EventTime
	b.states[event.Symbol] = state
	b.quotes[event.Symbol] = model.Quote{Market: "alpaca", Symbol: event.Symbol, Feed: "binance-stock-midpoint", Price: bid + (ask-bid)/2, Bid: bid, Ask: ask, Time: stamp}
	if b.active != nil {
		b.active[event.Symbol] = true
	}
	b.notifyLocked()
}
