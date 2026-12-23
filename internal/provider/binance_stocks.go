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

// StockQuoteMaxAge applies at stream receipt, sampling, and alert evaluation.
const StockQuoteMaxAge = 30 * time.Second

type stockState struct {
	phase      string
	phaseTime  time.Time
	status     string
	statusTime time.Time
	quoteEvent int64
	quote      model.Quote
	session    model.StockSession
	active     bool // At least one valid quote on this connection.
	changed    chan struct{}
}

func (s *stockState) notifyLocked() {
	if s.changed != nil {
		close(s.changed)
		s.changed = nil
	}
}

// The price stream is a display snapshot. Its latest trade time is nullable
// and is not the timestamp of either regular-session close.
type stockRate struct {
	Symbol string          `json:"s"`
	Phase  string          `json:"mp"`
	Time   int64           `json:"t"`
	Last   json.RawMessage `json:"lrc"`
	Prior  json.RawMessage `json:"prc"`
	Today  json.RawMessage `json:"tc"`
}

func sessionPrice(raw json.RawMessage) float64 {
	var number json.Number
	if json.Unmarshal(raw, &number) != nil {
		return 0
	}
	value, err := number.Float64()
	if err != nil || !validPrice(value) {
		return 0
	}
	return value
}

func (r stockRate) session(now time.Time) model.StockSession {
	phase, last := stockPhase(r.Phase), sessionPrice(r.Last)
	if phase == "" || last == 0 {
		return model.StockSession{}
	}
	// During rollover Binance keeps the old pair until the closing minute
	// is final. Require today's close in POST, including on early closes.
	hasToday := len(r.Today) > 0 && string(r.Today) != "null"
	if (phase == "POST" || phase == "C" && hasToday) && sessionPrice(r.Today) != last {
		return model.StockSession{}
	}
	return model.StockSession{Close: last, PreviousClose: sessionPrice(r.Prior), Phase: phase, ReceivedAt: now}
}

// BinanceStocks receives public cash-equity BBOs; it never supplies backfilled history.
// Construction is offline. The owner must start Run and cancel/wait for it on shutdown.
type BinanceStocks struct {
	states                        map[string]*stockState // Keys and pointers are immutable after construction.
	base                          string
	mu                            sync.Mutex
	running, connected, attempted bool
	initErr                       error
}

func NewBinanceStocks(wsBase string, symbols []string) *BinanceStocks {
	b := &BinanceStocks{base: wsBase, states: make(map[string]*stockState)}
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
		if _, exists := b.states[symbol]; exists {
			b.initErr = errors.New("duplicate stock symbol")
			continue
		}
		b.states[symbol] = &stockState{}
	}
	return b
}

// StockSession does not wait for a BBO, which may be absent all weekend.
func (b *BinanceStocks) StockSession(symbol string) model.StockSession {
	b.mu.Lock()
	defer b.mu.Unlock()
	state := b.states[symbol]
	if state == nil || !b.connected {
		return model.StockSession{}
	}
	s := state.session
	// Three-second pushes can rotate through batches of different tickers.
	if age := time.Since(s.ReceivedAt); age < 0 || age > 10*time.Minute {
		return model.StockSession{}
	}
	return s
}

// Retain last-known prices and halt ordering for display across reconnects.
// Neither a session close nor an active quote can cross connections.
func (b *BinanceStocks) setConnectedLocked(connected bool) {
	b.connected = connected
	b.attempted = true
	for _, state := range b.states {
		state.active = false
		state.session = model.StockSession{}
		state.notifyLocked()
	}
}

func (b *BinanceStocks) latestLocked(state *stockState) (model.Quote, error) {
	q := state.quote
	q.Phase, q.TradingStatus = state.phase, state.status
	if b.attempted && (!b.connected || (!state.active && !q.Time.IsZero())) {
		return q, ErrStreamDisconnected
	}
	if b.connected {
		if state.status != "" && state.status != "TRADING_RESUMED" && state.status != "SHORT_SALE_RESTRICTED" {
			return q, ErrMarketHalted
		}
		if state.phase == "C" {
			return q, ErrMarketClosed
		}
		if state.active {
			if age := time.Since(q.Time); age < 0 || age > StockQuoteMaxAge {
				return q, errors.New("stock quote is stale")
			}
			return q, nil
		}
	}
	return q, ErrStockWarmingUp
}

func (b *BinanceStocks) Latest(ctx context.Context, symbol string) (model.Quote, error) {
	state := b.states[symbol]
	if state == nil {
		return model.Quote{}, errResponse
	}
	_, hasDeadline := ctx.Deadline()
	for {
		if err := ctx.Err(); err != nil {
			return model.Quote{}, err
		}
		b.mu.Lock()
		q, err := b.latestLocked(state)
		if err != ErrStockWarmingUp || (!b.running && !hasDeadline) {
			b.mu.Unlock()
			return q, err
		}
		if state.changed == nil {
			state.changed = make(chan struct{})
		}
		ch := state.changed
		b.mu.Unlock()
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
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		b.running = false
		b.setConnectedLocked(false)
		b.mu.Unlock()
	}()
	streams := []string{"price", "calendar"}
	for s := range b.states {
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
		b.setConnectedLocked(false)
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
	b.setConnectedLocked(true)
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

func (s *stockState) setPhaseLocked(phase string, stamp time.Time) {
	if phase == "" || stamp.Before(s.phaseTime) {
		return
	}
	if s.session.Phase != phase {
		s.session = model.StockSession{}
	}
	if s.phase != phase {
		s.phase = phase
		s.notifyLocked()
	}
	s.phaseTime = stamp
}

func (b *BinanceStocks) receiveState(stream string, raw json.RawMessage) bool {
	if stream != "price" && stream != "calendar" && !strings.HasSuffix(stream, "@tradingStatus") {
		return false
	}
	var ev struct {
		Event  string      `json:"e"`
		Symbol string      `json:"symbol"`
		Status string      `json:"status"`
		Time   int64       `json:"time"`
		To     string      `json:"to"`
		TS     int64       `json:"ts"`
		Rates  []stockRate `json:"rates"`
	}
	if json.Unmarshal(raw, &ev) != nil {
		return true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.connected {
		return true
	}
	switch {
	case stream == "price" && ev.Event == "price":
		receivedAt := time.Now().UTC()
		for _, r := range ev.Rates {
			if state := b.states[r.Symbol]; state != nil {
				stamp := time.UnixMilli(r.Time)
				if validTime(stamp) && !stamp.After(receivedAt) {
					state.setPhaseLocked(stockPhase(r.Phase), stamp)
				}
				session := r.session(receivedAt)
				if state.phase != "" && session.Phase != state.phase {
					session = model.StockSession{}
				}
				state.session = session
			}
		}
	case stream == "calendar" && ev.Event == "calendar":
		stamp := time.UnixMilli(ev.TS)
		if validTime(stamp) && !stamp.After(time.Now()) {
			phase := stockPhase(ev.To)
			for _, state := range b.states {
				state.setPhaseLocked(phase, stamp)
			}
		}
	case stream == ev.Symbol+"@tradingStatus" && ev.Event == "tradingStatus":
		if state := b.states[ev.Symbol]; state != nil && ev.Status != "" {
			stamp := time.UnixMilli(ev.Time)
			if validTime(stamp) && !stamp.Before(state.statusTime) && !(stamp.After(time.Now()) && (ev.Status == "TRADING_RESUMED" || ev.Status == "SHORT_SALE_RESTRICTED")) {
				state.status = ev.Status
				state.statusTime = stamp
				state.notifyLocked()
			}
		}
	}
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
	state := b.states[event.Symbol]
	if state == nil || env.Stream != event.Symbol+"@quote" {
		return
	}
	bid, bidErr := strconv.ParseFloat(event.Bid, 64)
	ask, askErr := strconv.ParseFloat(event.Ask, 64)
	stamp := time.UnixMilli(event.Time).UTC()
	now := time.Now()
	if bidErr != nil || askErr != nil || !validPrice(bid) || !validPrice(ask) || bid > ask || !validTime(stamp) || stamp.After(now) || now.Sub(stamp) > StockQuoteMaxAge {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	previous := state.quote.Time
	if !b.connected || stamp.Before(previous) || (stamp.Equal(previous) && event.EventTime <= state.quoteEvent) {
		return
	}
	state.quoteEvent = event.EventTime
	state.quote = model.Quote{Market: "alpaca", Symbol: event.Symbol, Feed: model.BinanceStockMidpointFeed, Price: bid + (ask-bid)/2, Bid: bid, Ask: ask, Time: stamp}
	state.active = true
	state.notifyLocked()
}
