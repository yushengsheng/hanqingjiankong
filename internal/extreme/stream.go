package extreme

import (
	"context"
	"net"
	"net/http"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Close the raw socket even during a blocked HTTP upgrade. Join cancellation
// callbacks so no callback can outlive the stream generation.
func dialStream(ctx context.Context, url string, timeout time.Duration) (*websocket.Conn, error) {
	dialCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var mu sync.Mutex
	var socket net.Conn
	closed := make(chan struct{})
	stop := context.AfterFunc(dialCtx, func() {
		defer close(closed)
		mu.Lock()
		defer mu.Unlock()
		if socket != nil {
			_ = socket.Close()
		}
	})
	d := websocket.Dialer{HandshakeTimeout: timeout, Proxy: http.ProxyFromEnvironment,
		NetDialContext: func(c context.Context, network, address string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(c, network, address)
			if err != nil {
				return nil, err
			}
			mu.Lock()
			socket = conn
			if dialCtx.Err() != nil {
				_ = conn.Close()
			}
			mu.Unlock()
			return conn, nil
		},
	}
	conn, resp, err := d.DialContext(dialCtx, url, http.Header{"User-Agent": {"market-watch/extreme"}})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if !stop() {
		<-closed
	}
	return conn, err
}

func (s *Scanner) setConnected(name string, connected bool) {
	if name == "spot" && s.spotDirectory != nil {
		s.spotDirectory.setConnected(connected)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	market := "binance_futures"
	if name == "spot" {
		market = "binance"
	}
	for _, w := range []string{"24h", "4h", "1h", "5m"} {
		gainers := s.gainers[w][:0]
		for _, item := range s.gainers[w] {
			if item.Market != market {
				gainers = append(gainers, item)
			}
		}
		s.gainers[w] = gainers
		losers := s.losers[w][:0]
		for _, item := range s.losers[w] {
			if item.Market != market {
				losers = append(losers, item)
			}
		}
		s.losers[w] = losers
	}
	for _, coin := range s.coins {
		if coin.Market == market {
			coin.Eligible = false
			coin.Has5m, coin.Has1h, coin.Has4h, coin.Has24h = false, false, false, false
		}
	}
	if name == "spot" {
		s.spotConnected = connected
	} else {
		s.futuresConnected = connected
	}
}

func (s *Scanner) readStream(ctx context.Context, conn *websocket.Conn, handler func([]byte) error) error {
	defer conn.Close()
	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(closed); _ = conn.Close() })
	defer func() {
		if !stop() {
			<-closed
		}
	}()
	idle := s.streamIdleTimeout
	if idle <= 0 {
		idle = 90 * time.Second
	}
	pingInterval := s.streamPingInterval
	if pingInterval <= 0 {
		pingInterval = 30 * time.Second
	}
	refresh := func() error { return conn.SetReadDeadline(time.Now().Add(idle)) }
	conn.SetReadLimit(4 << 20)
	conn.SetPongHandler(func(string) error { return refresh() })
	conn.SetPingHandler(func(data string) error {
		if err := refresh(); err != nil {
			return err
		}
		return conn.WriteControl(websocket.PongMessage, []byte(data), time.Now().Add(5*time.Second))
	})
	pingDone, pingStop := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(pingDone)
		ticker := time.NewTicker(pingInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-pingStop:
				return
			case <-ticker.C:
				if err := conn.WriteControl(websocket.PingMessage, nil, time.Now().Add(5*time.Second)); err != nil {
					_ = conn.Close()
					return
				}
			}
		}
	}()
	defer func() { close(pingStop); <-pingDone }()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := refresh(); err != nil {
			return err
		}
		_, message, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		if err := handler(message); err != nil {
			s.logger.Debug("invalid extreme stream message", "err", err)
		}
	}
}

func (s *Scanner) runStream(ctx context.Context, name, url string, handler func([]byte) error) {
	backoff := time.Second
	for ctx.Err() == nil {
		timeout := s.streamHandshakeTimeout
		if timeout <= 0 {
			timeout = 10 * time.Second
		}
		conn, err := dialStream(ctx, url, timeout)
		if err == nil {
			s.setConnected(name, true)
			s.logger.Info("extreme stream connected", "stream", name)
			backoff = time.Second
			err = s.readStream(ctx, conn, handler)
			s.setConnected(name, false)
		}
		if ctx.Err() != nil {
			return
		}
		s.logger.Warn("extreme stream unavailable, retrying", "stream", name, "err", err, "backoff", backoff)
		timer := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if backoff < 30*time.Second {
			backoff *= 2
			if backoff > 30*time.Second {
				backoff = 30 * time.Second
			}
		}
	}
}
