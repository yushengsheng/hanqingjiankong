package provider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gorilla/websocket"
	"marketwatch/internal/model"
)

func stockServer(t *testing.T, handler func(*websocket.Conn, *http.Request)) string {
	t.Helper()
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		handler(conn, r)
	}))
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/equity"
}
func stockSend(c *websocket.Conn, stream string, data any) error {
	return c.WriteJSON(map[string]any{"stream": stream, "data": data})
}
func stockBBO(symbol string, stamp int64) map[string]any {
	return map[string]any{"e": "quote", "s": symbol, "bp": "100", "ap": "102", "T": stamp, "E": stamp + 1000}
}
func startStock(t *testing.T, b *BinanceStocks) context.CancelFunc {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("Run: %v", err)
			}
		case <-time.After(time.Second):
			t.Error("Run did not stop")
		}
	})
	return cancel
}
func TestBinanceStocksRejectsInvalidBBO(t *testing.T) {
	now := time.Now().Add(-time.Second).UnixMilli()
	cases := []struct {
		name, stream string
		change       func(map[string]any)
	}{
		{"cross-symbol", "QQQ@quote", func(m map[string]any) { m["s"] = "AAPL" }},
		{"unconfigured", "AAPL@quote", func(m map[string]any) { m["s"] = "AAPL" }},
		{"event-type", "QQQ@quote", func(m map[string]any) { m["e"] = "price" }},
		{"null-time", "QQQ@quote", func(m map[string]any) { m["T"] = nil }},
		{"missing-time", "QQQ@quote", func(m map[string]any) { delete(m, "T") }},
		{"future", "QQQ@quote", func(m map[string]any) { m["T"] = time.Now().Add(time.Hour).UnixMilli() }},
		{"stale", "QQQ@quote", func(m map[string]any) { m["T"] = time.Now().Add(-time.Hour).UnixMilli() }},
		{"zero-bid", "QQQ@quote", func(m map[string]any) { m["bp"] = "0" }},
		{"negative-ask", "QQQ@quote", func(m map[string]any) { m["ap"] = "-1" }},
		{"crossed", "QQQ@quote", func(m map[string]any) { m["bp"] = "103" }},
		{"nan", "QQQ@quote", func(m map[string]any) { m["bp"] = "NaN" }},
		{"infinity", "QQQ@quote", func(m map[string]any) { m["ap"] = "+Inf" }},
		{"overflow", "QQQ@quote", func(m map[string]any) { m["ap"] = "1e9999" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBinanceStocks("ws://127.0.0.1/equity", []string{"QQQ"})
			b.connected = true
			m := stockBBO("QQQ", now)
			tc.change(m)
			raw, _ := json.Marshal(map[string]any{"stream": tc.stream, "data": m})
			b.receive(raw)
			if state := b.states["QQQ"]; state.quote != (model.Quote{}) || state.active {
				t.Fatalf("invalid quote cached: %+v", state.quote)
			}
		})
	}
	b := NewBinanceStocks("ws://127.0.0.1/equity", []string{"QQQ"})
	b.connected = true
	for _, raw := range []string{`null`, `{`, `{"stream":"QQQ@quote","data":null}`} {
		b.receive([]byte(raw))
	}
	if b.states["QQQ"].quote != (model.Quote{}) {
		t.Fatal("malformed payload cached")
	}
}

func TestBinanceStocksDoesNotRegressQuoteTime(t *testing.T) {
	b := NewBinanceStocks("ws://127.0.0.1/equity", []string{"QQQ"})
	b.connected = true
	stamp := time.Now().Add(-time.Second).UnixMilli()
	raw, _ := json.Marshal(map[string]any{"stream": "QQQ@quote", "data": stockBBO("QQQ", stamp)})
	b.receive(raw)
	m := stockBBO("QQQ", stamp-1000)
	m["bp"] = "1"
	raw, _ = json.Marshal(map[string]any{"stream": "QQQ@quote", "data": m})
	b.receive(raw)
	q, err := b.Latest(context.Background(), "QQQ")
	if err != nil || q.Price != 101 || q.Time.UnixMilli() != stamp {
		t.Fatalf("regressed: %+v %v", q, err)
	}
}

func stockReceive(b *BinanceStocks, stream string, data any) {
	raw, _ := json.Marshal(map[string]any{"stream": stream, "data": data})
	b.receive(raw)
}

func TestStockWaitersFollowTheirSymbol(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := NewBinanceStocks("wss://example.invalid", []string{"QQQ", "AAPL", "SPY"})
		b.running = true
		b.setConnectedLocked(true)
		wait := func(symbol string) <-chan error {
			done := make(chan error, 1)
			go func() {
				_, err := b.Latest(t.Context(), symbol)
				done <- err
			}()
			return done
		}
		a, bbo, halted, offline := wait("QQQ"), wait("QQQ"), wait("AAPL"), wait("SPY")
		synctest.Wait()
		channel := b.states["AAPL"].changed
		stamp := time.Now().UnixMilli()
		stockReceive(b, "QQQ@quote", stockBBO("QQQ", stamp))
		synctest.Wait()
		if <-a != nil || <-bbo != nil || b.states["QQQ"].changed != nil {
			t.Fatal("quote must release both subscribers without keeping an idle channel")
		}
		if channel == nil || channel != b.states["AAPL"].changed {
			t.Fatal("a different symbol woke the pending lookup")
		}
		stockReceive(b, "AAPL@tradingStatus", map[string]any{"e": "tradingStatus", "symbol": "AAPL", "status": "TRADING_HALTED", "time": stamp})
		if !errors.Is(<-halted, ErrMarketHalted) {
			t.Fatal("a halt must release pending lookups before a first quote")
		}
		b.mu.Lock()
		b.setConnectedLocked(false)
		b.mu.Unlock()
		if !errors.Is(<-offline, ErrStreamDisconnected) {
			t.Fatal("disconnect left a pending lookup")
		}
	})
}

func TestBinanceStocksSessionWithoutQuotes(t *testing.T) {
	b := NewBinanceStocks("wss://example.invalid", []string{"QQQ", "AAPL"})
	b.connected = true
	start := time.Now()
	b.receive([]byte(`{"stream":"price","data":{"e":"price","rates":[
		{"s":"QQQ","mp":"C","t":null,"p":"123","pc":"987","lrc":"104.5000","prc":"102"},
		{"s":"AAPL","mp":"C","t":1700000000000,"lrc":"25","prc":null},
		{"s":"OTHER","mp":"C","lrc":"888"}
	]}}`))
	got := b.StockSession("QQQ")
	if got.Close != 104.5 || got.PreviousClose != 102 || got.Phase != "C" || got.ReceivedAt.Location() != time.UTC ||
		got.ReceivedAt.Before(start) || got.ReceivedAt.After(time.Now()) {
		t.Fatalf("closed session without BBO: %+v", got)
	}
	if a := b.StockSession("AAPL"); a.Close != 25 || a.PreviousClose != 0 || a.ReceivedAt != got.ReceivedAt {
		t.Fatalf("latest trade timestamp substituted for snapshot time: %+v", a)
	}
	if b.StockSession("OTHER") != (model.StockSession{}) || b.states["QQQ"].quote != (model.Quote{}) || b.states["AAPL"].quote != (model.Quote{}) {
		t.Fatal("session leaked untracked symbol or created an alert quote")
	}
	b.connected = false
	if b.StockSession("QQQ") != (model.StockSession{}) {
		t.Fatal("disconnected snapshot was published")
	}
	b.connected = true
	got.ReceivedAt = time.Now().Add(-2 * time.Minute)
	b.states["QQQ"].session = got
	stockReceive(b, "price", map[string]any{"e": "price", "rates": []any{map[string]any{"s": "AAPL", "mp": "C", "lrc": "26"}}})
	if b.StockSession("QQQ") != got {
		t.Fatal("snapshot expired between rotating batches")
	}
	got.ReceivedAt = time.Now().Add(-10*time.Minute - time.Second)
	b.states["QQQ"].session = got
	if b.StockSession("QQQ") != (model.StockSession{}) {
		t.Fatal("stale snapshot survived missed price pushes")
	}
}

func TestBinanceStocksSessionCloseRollover(t *testing.T) {
	b := NewBinanceStocks("wss://example.invalid", []string{"QQQ"})
	b.connected = true
	stamp := time.Now().Add(-time.Second).UnixMilli()
	stockReceive(b, "QQQ@quote", stockBBO("QQQ", stamp))
	push := func(phase string, last, prior, today any) model.StockSession {
		rate := map[string]any{"s": "QQQ", "mp": phase, "lrc": last, "prc": prior, "tc": today, "t": stamp}
		stockReceive(b, "price", map[string]any{"e": "price", "rates": []any{rate}})
		return b.StockSession("QQQ")
	}
	if s := push("O", "121", "120", nil); s.Close != 121 || s.PreviousClose != 120 || s.Phase != "O" {
		t.Fatalf("in-session reference pair: %+v", s)
	}
	stockReceive(b, "calendar", map[string]any{"e": "calendar", "to": "POST_MARKET", "ts": stamp})
	if b.StockSession("QQQ") != (model.StockSession{}) {
		t.Fatal("pre-transition pair was retained in the new phase")
	}
	stockReceive(b, "price", map[string]any{"e": "price", "rates": []any{map[string]any{"s": "QQQ", "mp": "O", "lrc": "121", "t": stamp - 1000}}})
	if b.StockSession("QQQ") != (model.StockSession{}) {
		t.Fatal("older market phase overrode a current transition")
	}
	for _, phase := range []string{"POST", "C"} {
		if s := push(phase, "121", "120", "122"); s != (model.StockSession{}) {
			t.Fatalf("old session reported as today's close during %s", phase)
		}
	}
	if s := push("POST", "121", "120", nil); s != (model.StockSession{}) {
		t.Fatal("retained close used before today's final close arrived")
	}
	if s := push("POST", "122", "121", "122.00"); s.Close != 122 || s.PreviousClose != 121 || s.Phase != "POST" {
		t.Fatalf("final close rejected: %+v", s)
	}
	for _, bad := range []any{nil, "", "0", "-1", "NaN", "1e999", map[string]any{}} {
		if got := push("O", bad, "121", nil); got != (model.StockSession{}) {
			t.Fatalf("invalid close accepted: %+v", got)
		}
	}
	if got := push("O", "122", "NaN", nil); got.PreviousClose != 0 || got.Close != 122 {
		t.Fatalf("bad previous close poisoned the current one: %+v", got)
	}
	q, err := b.Latest(context.Background(), "QQQ")
	if err != nil || q.Price != 101 || q.Time.UnixMilli() != stamp || q.Bid != 100 || q.Ask != 102 {
		t.Fatalf("session data changed monitor BBO: %+v %v", q, err)
	}
}

func TestBinanceStocksPhaseAndHaltGuards(t *testing.T) {
	b := NewBinanceStocks("ws://127.0.0.1/equity", []string{"QQQ", "AAPL"})
	b.connected = true
	stamp := time.Now().Add(-time.Second).UnixMilli()
	stockReceive(b, "QQQ@quote", stockBBO("QQQ", stamp))
	stockReceive(b, "price", map[string]any{"e": "price", "rates": []any{map[string]any{"s": "QQQ", "p": "9999", "t": stamp, "mp": "C"}}})
	q, err := b.Latest(context.Background(), "QQQ")
	if !errors.Is(err, ErrMarketClosed) || q.Price != 101 || q.Phase != "C" {
		t.Fatalf("closed: %+v %v", q, err)
	}
	stockReceive(b, "price", map[string]any{"e": "price", "rates": []any{map[string]any{"s": "AAPL", "p": "1", "t": stamp, "mp": "O"}}})
	if _, err = b.Latest(context.Background(), "QQQ"); !errors.Is(err, ErrMarketClosed) {
		t.Fatalf("partial cleared phase: %v", err)
	}
	stockReceive(b, "calendar", map[string]any{"e": "calendar", "to": "MARKET_OPEN", "ts": stamp + 100})
	stockReceive(b, "price", map[string]any{"e": "price", "rates": []any{map[string]any{"s": "QQQ", "p": "2", "t": stamp - 100, "mp": "C"}}})
	q, err = b.Latest(context.Background(), "QQQ")
	if err != nil || q.Phase != "O" || q.Price != 101 {
		t.Fatalf("old price regressed calendar: %+v %v", q, err)
	}
	stockReceive(b, "QQQ@tradingStatus", map[string]any{"e": "tradingStatus", "symbol": "QQQ", "status": "TRADING_HALTED", "time": stamp + 200})
	q, err = b.Latest(context.Background(), "QQQ")
	if !errors.Is(err, ErrMarketHalted) || q.TradingStatus != "TRADING_HALTED" {
		t.Fatalf("halt: %+v %v", q, err)
	}
	stockReceive(b, "QQQ@quote", stockBBO("QQQ", stamp+300))
	stockReceive(b, "QQQ@tradingStatus", map[string]any{"e": "tradingStatus", "symbol": "QQQ", "status": "TRADING_RESUMED", "time": stamp + 100})
	if _, err = b.Latest(context.Background(), "QQQ"); !errors.Is(err, ErrMarketHalted) {
		t.Fatalf("old resume cleared halt: %v", err)
	}
	stockReceive(b, "QQQ@tradingStatus", map[string]any{"e": "tradingStatus", "symbol": "QQQ", "status": "TRADING_RESUMED", "time": stamp + 400})
	stockReceive(b, "QQQ@quote", stockBBO("QQQ", stamp+500))
	if _, err = b.Latest(context.Background(), "QQQ"); err != nil {
		t.Fatalf("resume: %v", err)
	}
}

func TestBinanceStocksReconnectInvalidatesOldQuotes(t *testing.T) {
	var connections atomic.Int32
	dropFirst := make(chan struct{}, 1)
	second := make(chan struct{})
	defer close(dropFirst)
	base := stockServer(t, func(c *websocket.Conn, r *http.Request) {
		n := connections.Add(1)
		if n == 1 {
			_ = c.WriteMessage(websocket.TextMessage, []byte(`{"stream":"price","data":{"e":"price","rates":[{"s":"QQQ","mp":"O","lrc":"98"}]}}`))
			_ = stockSend(c, "QQQ@quote", stockBBO("QQQ", time.Now().Add(-time.Second).UnixMilli()))
			<-dropFirst
			return
		}
		if n == 2 {
			// Wait for the client's reader, not just the HTTP upgrade.
			c.SetPongHandler(func(string) error { close(second); return nil })
			_ = c.WriteMessage(websocket.PingMessage, nil)
		}
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
	b := NewBinanceStocks(base, []string{"QQQ"})
	startStock(t, b)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := b.Latest(ctx, "QQQ"); err != nil {
		t.Fatal(err)
	}
	if b.StockSession("QQQ").Close != 98 {
		t.Fatal("session missing on first connection")
	}
	dropFirst <- struct{}{}
	select {
	case <-second:
	case <-time.After(2 * time.Second):
		t.Fatal("no reconnect")
	}
	ctx2, cancel2 := context.WithTimeout(context.Background(), 40*time.Millisecond)
	defer cancel2()
	q, err := b.Latest(ctx2, "QQQ")
	if err == nil || q.Price != 101 {
		t.Fatalf("old price became fresh: %+v %v", q, err)
	}
	if b.StockSession("QQQ") != (model.StockSession{}) {
		t.Fatal("old session became fresh on reconnect")
	}
}

func TestBinanceStocksCancelDuringHandshake(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { close(entered); <-release }))
	defer func() { close(release); s.Close() }()
	b := NewBinanceStocks("ws"+strings.TrimPrefix(s.URL, "http"), []string{"QQQ"})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	<-entered
	cancel()
	select {
	case <-done:
	case <-time.After(250 * time.Millisecond):
		t.Fatal("handshake cancellation blocked")
	}
}

func TestBinanceStocksBoundsAndValidation(t *testing.T) {
	symbols := make([]string, 101)
	for i := range symbols {
		symbols[i] = "S" + strconv.Itoa(i)
	}
	for _, tc := range []struct {
		base    string
		symbols []string
	}{
		{"ws://127.0.0.1", symbols}, {"ws://127.0.0.1", []string{"QQQ@quote"}}, {"ws://127.0.0.1", []string{"QQQ", "QQQ"}},
		{"https://example.com", []string{"QQQ"}}, {"ws://example.com", []string{"QQQ"}},
		{"wss://user:secret@example.com", []string{"QQQ"}}, {"wss://example.com?token=x", []string{"QQQ"}}, {"wss://example.com/#fragment", []string{"QQQ"}},
	} {
		b := NewBinanceStocks(tc.base, tc.symbols)
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		err := b.Run(ctx)
		cancel()
		if err == nil || errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("invalid configuration not rejected: %+v %v", tc, err)
		}
	}
}

func TestBinanceStocksCachedQuoteExpires(t *testing.T) {
	b := NewBinanceStocks("ws://127.0.0.1", []string{"QQQ"})
	b.connected = true
	stockReceive(b, "QQQ@quote", stockBBO("QQQ", time.Now().Add(-time.Second).UnixMilli()))
	b.states["QQQ"].quote.Time = time.Now().Add(-time.Minute)
	if q, err := b.Latest(context.Background(), "QQQ"); err == nil || q.Price != 101 {
		t.Fatalf("expired quote accepted: %+v %v", q, err)
	}
}

func TestBinanceStocksPingAndMessageBound(t *testing.T) {
	pong := make(chan string, 1)
	base := stockServer(t, func(c *websocket.Conn, r *http.Request) {
		c.SetPongHandler(func(s string) error { pong <- s; return nil })
		_ = c.WriteControl(websocket.PingMessage, []byte("stock-heartbeat"), time.Now().Add(time.Second))
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
	b := NewBinanceStocks(base, []string{"QQQ"})
	startStock(t, b)
	select {
	case s := <-pong:
		if s != "stock-heartbeat" {
			t.Fatalf("pong=%q", s)
		}
	case <-time.After(time.Second):
		t.Fatal("missing pong")
	}
	oversized := stockServer(t, func(c *websocket.Conn, r *http.Request) {
		_ = c.WriteMessage(websocket.TextMessage, []byte(strings.Repeat("x", (4<<20)+1)))
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
	b2 := NewBinanceStocks(oversized, []string{"QQQ"})
	startStock(t, b2)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := b2.Latest(ctx, "QQQ")
	if !errors.Is(err, ErrStreamDisconnected) {
		t.Fatalf("oversized message did not disconnect: %v", err)
	}
}

func TestBinanceStocksSameTimestampNewEventAndFutureResume(t *testing.T) {
	b := NewBinanceStocks("ws://127.0.0.1", []string{"QQQ"})
	b.connected = true
	stamp := time.Now().Add(-time.Second).UnixMilli()
	stockReceive(b, "QQQ@quote", stockBBO("QQQ", stamp))
	m := stockBBO("QQQ", stamp)
	m["bp"] = "101"
	m["E"] = stamp + 2000
	stockReceive(b, "QQQ@quote", m)
	q, err := b.Latest(context.Background(), "QQQ")
	if err != nil || q.Price != 101.5 {
		t.Fatalf("same T new E rejected: %+v %v", q, err)
	}
	stockReceive(b, "QQQ@tradingStatus", map[string]any{"e": "tradingStatus", "symbol": "QQQ", "status": "TRADING_HALTED", "time": stamp})
	stockReceive(b, "QQQ@tradingStatus", map[string]any{"e": "tradingStatus", "symbol": "QQQ", "status": "TRADING_RESUMED", "time": time.Now().Add(time.Minute).UnixMilli()})
	if _, err = b.Latest(context.Background(), "QQQ"); !errors.Is(err, ErrMarketHalted) {
		t.Fatalf("future resume enabled old BBO: %v", err)
	}
}

func TestBinanceStocksLiveReadOnly(t *testing.T) {
	if os.Getenv("MARKETWATCH_LIVE_STOCKS") != "1" {
		t.Skip("opt-in public stock websocket check")
	}
	b := NewBinanceStocks("wss://nbstream.binance.com/equity", []string{"QQQ", "AAPL"})
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- b.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Error("live Run did not stop")
		}
	}()
	for _, symbol := range []string{"QQQ", "AAPL"} {
		var q model.Quote
		var err error
		for ctx.Err() == nil {
			q, err = b.Latest(ctx, symbol)
			if err == nil || errors.Is(err, ErrMarketClosed) || errors.Is(err, ErrMarketHalted) {
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(100 * time.Millisecond):
			}
		}
		if q.Time.IsZero() || q.Bid <= 0 || q.Ask < q.Bid || q.Feed != "binance-stock-midpoint" {
			t.Fatalf("live %s: %+v %v", symbol, q, err)
		}
		t.Logf("symbol=%s midpoint=%g bid=%g ask=%g T=%s age=%s phase=%q status=%q err=%v", symbol, q.Price, q.Bid, q.Ask, q.Time.Format(time.RFC3339Nano), time.Since(q.Time), q.Phase, q.TradingStatus, err)
	}
}

func TestBinanceStocksEmptyAndRestartPendingAreOffline(t *testing.T) {
	b := NewBinanceStocks("ws://127.0.0.1", nil)
	emptyCtx, emptyCancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer emptyCancel()
	if err := b.Run(emptyCtx); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("empty stock stream started: %v", err)
	}
	b = NewBinanceStocks("ws://127.0.0.1", []string{"QQQ"})
	b.setConnectedLocked(true)
	stockReceive(b, "QQQ@quote", stockBBO("QQQ", time.Now().Add(-time.Second).UnixMilli()))
	b.setConnectedLocked(false)
	b.setConnectedLocked(true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if _, err := b.Latest(ctx, "QQQ"); !errors.Is(err, ErrStreamDisconnected) {
		t.Fatalf("reconnect awaiting BBO: %v", err)
	}
}

func TestBinanceStocksMidpointLifecycle(t *testing.T) {
	var requests atomic.Int32
	stamp := time.Now().Add(-time.Second).UnixMilli()
	base := stockServer(t, func(c *websocket.Conn, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/equity/stream" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-MBX-APIKEY") != "" {
			t.Error("unexpected request")
		}
		streams := r.URL.Query().Get("streams")
		for _, s := range []string{"QQQ@quote", "QQQ@tradingStatus", "price", "calendar"} {
			if !strings.Contains(streams, s) {
				t.Errorf("missing stream %s", s)
			}
		}
		_ = stockSend(c, "QQQ@quote", stockBBO("QQQ", stamp))
		for {
			if _, _, err := c.ReadMessage(); err != nil {
				return
			}
		}
	})
	b := NewBinanceStocks(base, []string{"QQQ"})
	if requests.Load() != 0 {
		t.Fatal("constructor accessed network")
	}
	if _, err := b.Latest(context.Background(), "QQQ"); !errors.Is(err, ErrStockWarmingUp) {
		t.Fatalf("before Run: %v", err)
	}
	if _, err := b.Anchor(context.Background(), "QQQ", time.Now(), time.Minute); !errors.Is(err, ErrNoHistory) {
		t.Fatalf("history: %v", err)
	}
	startStock(t, b)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	q, err := b.Latest(ctx, "QQQ")
	if err != nil || q.Price != 101 || q.Bid != 100 || q.Ask != 102 || q.Feed != "binance-stock-midpoint" || q.Market != "alpaca" || q.Symbol != "QQQ" || q.Time.UnixMilli() != stamp || q.Phase != "" || q.TradingStatus != "" {
		t.Fatalf("quote=%+v err=%v", q, err)
	}
	encoded, _ := json.Marshal(q)
	if !strings.Contains(string(encoded), `"bid":100`) {
		t.Fatalf("missing bid: %s", encoded)
	}
}
