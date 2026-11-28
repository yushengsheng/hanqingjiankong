package stockradar

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

const bidTestTimeout = 4 * time.Second

type bidTestRequest struct {
	Method string   `json:"method"`
	Params []string `json:"params"`
	ID     uint64   `json:"id"`
}

func bidTestReadRequest(t *testing.T, c *websocket.Conn) (req bidTestRequest, ok bool) {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(bidTestTimeout)); err != nil {
		t.Error(err)
		return req, false
	}
	if err := c.ReadJSON(&req); err != nil {
		t.Errorf("read subscription: %v", err)
		return req, false
	}
	if req.Method != "SUBSCRIBE" || req.ID == 0 {
		t.Errorf("invalid Stocks subscription: %+v", req)
		return req, false
	}
	return req, true
}

func bidTestText(c *websocket.Conn, raw string) error {
	if err := c.SetWriteDeadline(time.Now().Add(bidTestTimeout)); err != nil {
		return err
	}
	return c.WriteMessage(websocket.TextMessage, []byte(raw))
}

func bidTestServer(t *testing.T, handler func(*websocket.Conn)) string {
	t.Helper()
	upgrader := websocket.Upgrader{}
	var handlers sync.WaitGroup
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handlers.Add(1)
		defer handlers.Done()
		if r.URL.Path != "/equity/ws" || r.URL.RawQuery != "" || r.Header.Get("X-MBX-APIKEY") != "" || r.Header.Get("Authorization") != "" {
			t.Error("not a keyless, bare Stocks upgrade")
			http.Error(w, "invalid fixture request", http.StatusBadRequest)
			return
		}
		c, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Errorf("upgrade: %v", err)
			return
		}
		defer c.Close()
		handler(c)
	}))
	t.Cleanup(func() {
		server.Close()
		handlers.Wait() // httptest.Server does not own hijacked sockets.
	})
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/equity/ws"
}

func bidTestWait[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case value := <-ch:
		return value
	case <-time.After(bidTestTimeout):
		t.Fatal("timed out waiting for loopback bid stream")
		var zero T
		return zero
	}
}

func bidTestRun(t *testing.T, s *Scanner, endpoint string, symbols []string) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.runBidStreams(ctx, endpoint, symbols)
	}()
	t.Cleanup(func() {
		cancel()
		bidTestWait(t, done)
	})
	return cancel, done
}

func bidTestCounts(s *Scanner) [2]int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return [2]int{s.bidConnections, s.bidSubscribed}
}

func TestBidStreamSubscriptionWaitsForSuccessfulACK(t *testing.T) {
	s := New("", nil, nil, nil, nil)
	observed := make(chan [2]int, 2)
	serverDone := make(chan struct{})
	url := bidTestServer(t, func(c *websocket.Conn) {
		defer close(serverDone)
		req, ok := bidTestReadRequest(t, c)
		if !ok {
			return
		}
		ping := func(payload string) error {
			return c.WriteControl(websocket.PingMessage, []byte(payload), time.Now().Add(bidTestTimeout))
		}
		c.SetPongHandler(func(payload string) error {
			switch payload {
			case "before ACK":
				observed <- bidTestCounts(s)
				if err := bidTestText(c, fmt.Sprintf(`{"id":%d,"result":null}`, req.ID)); err != nil {
					return err
				}
				return ping("after ACK")
			case "after ACK":
				observed <- bidTestCounts(s)
				return nil
			default:
				return fmt.Errorf("unexpected pong payload: %q", payload)
			}
		})
		if !slices.Equal(req.Params, []string{"AAPL@quote", "BRK.B@quote", "TEST/A@quote"}) {
			t.Errorf("wrong subscription params: %v", req.Params)
		}
		frames := []string{
			fmt.Sprintf(`{"id":%d,"result":null}`, req.ID+1),
			fmt.Sprintf(`{"id":%d,"Result":null}`, req.ID),
			fmt.Sprintf(`{"id":%d,"result":null,"resu\u006ct":null}`, req.ID),
			fmt.Sprintf(`{"id":%d,"result":[]}`, req.ID),
			fmt.Sprintf(`{"id":%d,"result":null,"Error":"not a success response"}`, req.ID),
			fmt.Sprintf(`{"id":%d,"result":null,"e":"quote"}`, req.ID),
		}
		for _, raw := range frames {
			if err := bidTestText(c, raw); err != nil {
				t.Error(err)
				return
			}
		}
		if err := ping("before ACK"); err != nil {
			t.Error(err)
			return
		}
		_, _, _ = c.ReadMessage() // Process both pongs, then block until client closes.
	})
	cancel, done := bidTestRun(t, s, url, []string{"AAPL", "BRK.B", "TEST/A"})
	if got := bidTestWait(t, observed); got != [2]int{} {
		t.Fatalf("counted subscription without a successful ACK: %v", got)
	}
	if got := bidTestWait(t, observed); got != [2]int{1, 3} {
		t.Fatalf("did not count acknowledged subscription: %v", got)
	}
	cancel()
	bidTestWait(t, done)
	bidTestWait(t, serverDone)
	if got := bidTestCounts(s); got != [2]int{} {
		t.Fatalf("connection counters leaked after cancel: %v", got)
	}
}

func TestBidStreamsShardAndPaceSubscriptions(t *testing.T) {
	type arrival struct {
		params []string
		at     time.Time
	}
	arrivals := make(chan arrival, 8)
	url := bidTestServer(t, func(c *websocket.Conn) {
		for {
			var req bidTestRequest
			if c.ReadJSON(&req) != nil {
				return
			}
			arrivals <- arrival{req.Params, time.Now()}
			if err := bidTestText(c, fmt.Sprintf(`{"id":%d,"result":null}`, req.ID)); err != nil {
				return
			}
		}
	})
	symbols := make([]string, 513)
	for i := range symbols {
		symbols[i] = fmt.Sprintf("S%05d", i)
	}
	s := New("", nil, nil, nil, nil)
	bidTestRun(t, s, url, symbols)
	var all []string
	var last, first, nextShard time.Time
	for range 5 {
		r := bidTestWait(t, arrivals)
		switch len(r.params) {
		case 1:
			nextShard = r.at
		case 128:
			if !last.IsZero() && r.at.Sub(last) < 250*time.Millisecond {
				t.Fatalf("control messages not paced: %v", r.at.Sub(last))
			}
			if first.IsZero() {
				first = r.at
			}
			last = r.at
		default:
			t.Fatalf("RPC batch size %d, want at most 128", len(r.params))
		}
		all = append(all, r.params...)
	}
	slices.Sort(all)
	for i, param := range all {
		if param != symbols[i]+"@quote" {
			t.Fatalf("subscription %d wrong: %s", i, param)
		}
	}
	if elapsed := nextShard.Sub(first); elapsed < 500*time.Millisecond {
		t.Fatalf("startup sockets not paced: %v apart", elapsed)
	}
	if !bidTestWaitCounts(t, s, [2]int{2, 513}) {
		t.Fatalf("wrong acknowledged coverage: %v", bidTestCounts(s))
	}
}

func bidTestSend(t *testing.T, c *websocket.Conn, frames ...string) bool {
	t.Helper()
	for _, raw := range frames {
		if err := bidTestText(c, raw); err != nil {
			t.Errorf("send bid fixture: %v", err)
			return false
		}
	}
	return true
}

func TestBidStreamAcceptsOnlyAcknowledgedMemberBBOWithSourceTime(t *testing.T) {
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL"},{"symbol":"QQQ"}]}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-time.Second).UnixMilli()
	quote := func(symbol, bid, ask string, sourceMS int64) string {
		return fmt.Sprintf(`{"e":"quote","E":%d,"s":%q,"bp":%q,"ap":%q,"T":%d}`, sourceMS+99, symbol, bid, ask, sourceMS)
	}
	pong := make(chan struct{}, 1)
	url := bidTestServer(t, func(c *websocket.Conn) {
		req, ok := bidTestReadRequest(t, c)
		if !ok {
			return
		}
		valid := quote("AAPL", "99.75", "100", stamp)
		bad := quote("AAPL", "88", "100", stamp)
		if !bidTestSend(t, c,
			quote("AAPL", "87", "100", stamp), // Must not be accepted before ACK.
			fmt.Sprintf(`{"id":%d,"result":null}`, req.ID),
			quote("QQQ", "91", "92", stamp), // In the catalog but not in this connection's shard.
			quote("AAPL", "101", "100", stamp),
			quote("AAPL", "NaN", "100", stamp),
			quote("AAPL", "-1", "100", stamp),
			quote("AAPL", "0", "100", stamp),
			quote("AAPL", "99", "+Inf", stamp),
			quote("AAPL", "99", "1e9999", stamp),
			strings.Replace(bad, `"T":`, `"t":`, 1),
			strings.Replace(bad, `"bp":`, `"BP":`, 1),
			strings.Replace(bad, `"e":"quote",`, ``, 1),
			strings.Replace(bad, `"e":"quote"`, `"e":"price"`, 1),
			strings.Replace(bad, `"bp":"88"`, `"bp":88`, 1),
			strings.Replace(bad, fmt.Sprintf(`"T":%d`, stamp), `"T":null`, 1),
			strings.Replace(bad, `"bp":"88"`, `"bp":"88","b\u0070":"89"`, 1),
			strings.TrimSuffix(bad, `}`)+`,"unknown":{"duplicate":1,"duplicate":2}}`,
			bad+`{}`,
			valid,
		) {
			return
		}
		if err := c.WriteControl(websocket.PingMessage, []byte("all BBOs sent"), time.Now().Add(bidTestTimeout)); err != nil {
			t.Error(err)
			return
		}
		c.SetPongHandler(func(payload string) error {
			if payload == "all BBOs sent" {
				pong <- struct{}{}
			}
			return nil
		})
		_, _, _ = c.ReadMessage()
	})
	cancel, done := bidTestRun(t, s, url, []string{"AAPL"})
	bidTestWait(t, pong)
	s.mu.RLock()
	apple, outside, link := s.entries["AAPL"].bid, s.entries["QQQ"].bid, s.entries["AAPL"].bidLink
	active := link != nil && link.active
	s.mu.RUnlock()
	if apple.At != stamp || apple.Price != 99.75 || !active {
		t.Fatalf("wrong acknowledged bid/source time or inactive link: %+v, active=%t", apple, active)
	}
	if outside.At != 0 || outside.Price != 0 {
		t.Fatalf("cross-shard quote ingested: %+v", outside)
	}
	cancel()
	bidTestWait(t, done)
	s.mu.RLock()
	active = link.active
	s.mu.RUnlock()
	if active {
		t.Fatal("disconnect retained BBO eligibility on former link")
	}
}

func TestBidStreamReconnectsWithBackoff(t *testing.T) {
	type attempt struct {
		id uint64
		at time.Time
	}
	reqs := make(chan attempt, 3)
	s := New("", nil, nil, nil, nil)
	url := bidTestServer(t, func(c *websocket.Conn) {
		req, ok := bidTestReadRequest(t, c)
		if !ok {
			return
		}
		if !slices.Equal(req.Params, []string{"AAPL@quote"}) {
			t.Errorf("changed subscription across reconnect: %+v", req)
		}
		// Keep transport open: a matching RPC failure should break the
		// pending handshake instead of waiting for its full ACK timeout.
		at := time.Now()
		if bidTestSend(t, c, fmt.Sprintf(`{"id":%d,"code":2,"msg":"fixture rejection"}`, req.ID)) {
			reqs <- attempt{req.ID, at}
			_, _, _ = c.ReadMessage()
		}
	})
	bidTestRun(t, s, url, []string{"AAPL"})
	first := bidTestWait(t, reqs)
	second := bidTestWait(t, reqs)
	third := bidTestWait(t, reqs)
	if first.id == second.id || second.id == third.id || first.id == third.id {
		t.Fatal("reconnect reused a request ID")
	}
	if second.at.Sub(first.at) < time.Second || third.at.Sub(second.at) < 2*time.Second {
		t.Fatalf("early retry without exponential backoff: first=%v second=%v", second.at.Sub(first.at), third.at.Sub(second.at))
	}
	if got := bidTestCounts(s); got != [2]int{} {
		t.Fatalf("counted a rejected subscription: %v", got)
	}
}

func TestBidStreamReconnectRequiresNewQuoteAndLink(t *testing.T) {
	s := New("", nil, nil, nil, nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL"}]}`), time.Now()); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(-time.Second).UnixMilli()
	firstPong := make(chan struct{}, 1)
	secondPong := make(chan struct{}, 1)
	thirdPong := make(chan struct{}, 1)
	var firstAccepted sync.Once
	releaseFirst := make(chan struct{})
	resume := make(chan struct{})
	url := bidTestServer(t, func(c *websocket.Conn) {
		first := false
		firstAccepted.Do(func() { first = true })
		req, ok := bidTestReadRequest(t, c)
		if !ok {
			return
		}
		ping := func(payload string) error {
			return c.WriteControl(websocket.PingMessage, []byte(payload), time.Now().Add(bidTestTimeout))
		}
		c.SetPongHandler(func(payload string) error {
			switch payload {
			case "first":
				firstPong <- struct{}{}
				select {
				case <-releaseFirst:
				case <-t.Context().Done():
				}
				return io.EOF // Close only the first socket.
			case "second":
				secondPong <- struct{}{}
				select {
				case <-resume:
				case <-t.Context().Done():
					return io.EOF
				}
				if !bidTestSend(t, c, fmt.Sprintf(`{"e":"quote","s":"AAPL","bp":"100","ap":"100","T":%d}`, stamp+1)) {
					return io.EOF
				}
				return ping("third")
			case "third":
				thirdPong <- struct{}{}
			}
			return nil
		})
		if !bidTestSend(t, c, fmt.Sprintf(`{"id":%d,"result":null}`, req.ID), fmt.Sprintf(`{"e":"quote","s":"AAPL","bp":"99","ap":"100","T":%d}`, stamp)) {
			return
		}
		payload := "second"
		if first {
			payload = "first"
		}
		if err := ping(payload); err != nil {
			t.Error(err)
			return
		}
		_, _, _ = c.ReadMessage()
	})
	bidTestRun(t, s, url, []string{"AAPL"})
	bidTestWait(t, firstPong)
	read := func() (bidPoint, *bidStream, bool) {
		s.mu.RLock()
		defer s.mu.RUnlock()
		e := s.entries["AAPL"]
		return e.bid, e.bidLink, e.bidLink != nil && e.bidLink.active
	}
	if _, _, active := read(); !active {
		t.Fatal("initial quote did not attach to its active link")
	}
	_, firstLink, _ := read()
	close(releaseFirst)
	bidTestWait(t, secondPong)
	if price, current, active := read(); active || current != firstLink || price.At != stamp {
		t.Fatalf("equal-time replay revived prior quote after reconnect: %+v %t", price, active)
	}
	close(resume)
	bidTestWait(t, thirdPong)
	if price, current, active := read(); !active || current == firstLink || price.At != stamp+1 || price.Price != 100 {
		t.Fatalf("new source quote did not attach to new active link: %+v %t", price, active)
	}
}

func TestBidStreamHeartbeatKeepsQuietSubscription(t *testing.T) {
	// Shorten the per-connection idle deadline without changing production
	// constants. A series of pings crosses more than one entire idle period.
	s := New("", nil, nil, nil, nil)
	pongs := make(chan struct{}, 3)
	const idle = 200 * time.Millisecond
	url := bidTestServer(t, func(c *websocket.Conn) {
		req, ok := bidTestReadRequest(t, c)
		if !ok || !bidTestSend(t, c, fmt.Sprintf(`{"id":%d,"result":null}`, req.ID)) {
			return
		}
		c.SetPongHandler(func(payload string) error {
			if payload == "heartbeat" {
				pongs <- struct{}{}
			}
			return nil
		})
		var pings sync.WaitGroup
		stop := make(chan struct{})
		pings.Go(func() {
			ticker := time.NewTicker(idle / 2)
			defer ticker.Stop()
			for range 3 {
				select {
				case <-stop:
					return
				case <-ticker.C:
					if c.WriteControl(websocket.PingMessage, []byte("heartbeat"), time.Now().Add(bidTestTimeout)) != nil {
						return
					}
				}
			}
		})
		_, _, _ = c.ReadMessage()
		close(stop)
		pings.Wait()
	})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.readBidShard(ctx, url, []string{"AAPL@quote"}, nil, idle)
	}()
	t.Cleanup(func() { cancel(); bidTestWait(t, done) })
	for range 3 {
		bidTestWait(t, pongs)
	}
	if got := bidTestCounts(s); got != [2]int{1, 1} {
		t.Fatalf("heartbeat did not keep subscription active: %v", got)
	}
	// No more pings or data: the socket must now expire while ctx is live.
	bidTestWait(t, done)
	if got := bidTestCounts(s); got != [2]int{} {
		t.Fatalf("idle expiry retained acknowledged counters: %v", got)
	}
}

func TestBidStreamCancelClosesSocketDuringStalledUpgrade(t *testing.T) {
	received := make(chan struct{})
	peerClosed := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		c, rw, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer c.Close()
		if err := c.SetReadDeadline(time.Now().Add(bidTestTimeout)); err != nil {
			t.Error(err)
			return
		}
		close(received)
		// Do not answer the HTTP upgrade. Wait for the actual client socket
		// to close (not just Run returning while a worker is leaked).
		_, err = rw.ReadByte()
		peerClosed <- err
	}))
	t.Cleanup(server.Close)
	s := New("", nil, nil, nil, nil)
	cancel, done := bidTestRun(t, s, "ws"+strings.TrimPrefix(server.URL, "http")+"/equity/ws", []string{"AAPL"})
	bidTestWait(t, received)
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("stalled upgrade did not abort promptly on cancellation")
	}
	if err := bidTestWait(t, peerClosed); err != io.EOF {
		t.Fatalf("upgrade socket was not closed by client: %v", err)
	}
	if got := bidTestCounts(s); got != [2]int{} {
		t.Fatalf("counted subscription during stalled upgrade: %v", got)
	}
}

func bidTestWaitCounts(t *testing.T, s *Scanner, want [2]int) bool {
	t.Helper()
	deadline := time.Now().Add(bidTestTimeout)
	for time.Now().Before(deadline) {
		if bidTestCounts(s) == want {
			return true
		}
		time.Sleep(time.Millisecond)
	}
	return false
}
