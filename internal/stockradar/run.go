package stockradar

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/gorilla/websocket"
)

const (
	catalogEndpoint      = "https://api.binance.com/sapi/v1/equity/market/exchangeInfo"
	priceEndpoint        = "wss://nbstream.binance.com/equity/ws/price"
	catalogRefresh       = 15 * time.Minute
	catalogRetry         = 2 * time.Minute
	cacheInterval        = time.Minute
	catalogRequestFailed = "Binance Stocks directory request failed"
	catalogKeyRejected   = "Binance Stocks directory rejected its API key"
)

var keyPattern = regexp.MustCompile(`^[A-Za-z0-9]{64}$`)

type catalogRateLimit struct{ delay time.Duration }

func (*catalogRateLimit) Error() string { return "Binance Stocks directory rate limited" }

var catalogClient = &http.Client{
	Transport:     &http.Transport{TLSHandshakeTimeout: 5 * time.Second, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Timeout:       10 * time.Second,
}

func fetchCatalog(ctx context.Context, endpoint, key string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, errors.New("cannot construct Binance Stocks directory request")
	}
	req.Header.Set("X-MBX-APIKEY", key)
	req.Header.Set("Accept", "application/json")
	r, err := catalogClient.Do(req)
	if err != nil {
		return nil, errors.New("Binance Stocks directory connection failed")
	}
	defer r.Body.Close()
	switch r.StatusCode {
	case http.StatusOK:
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, errors.New(catalogKeyRejected)
	case http.StatusBadRequest:
		const maxErrorBody = 8 << 10
		body, err := io.ReadAll(io.LimitReader(r.Body, maxErrorBody+1))
		var failure struct {
			Code int `json:"code"`
		}
		if err == nil && len(body) <= maxErrorBody && json.Unmarshal(body, &failure) == nil && (failure.Code == -2014 || failure.Code == -2015) {
			return nil, errors.New(catalogKeyRejected)
		}
		return nil, errors.New(catalogRequestFailed)
	case http.StatusTooManyRequests, http.StatusTeapot:
		return nil, &catalogRateLimit{retryAfter(r)}
	case http.StatusUnavailableForLegalReasons:
		return nil, errors.New("Binance Stocks directory unavailable in this region")
	default:
		return nil, errors.New(catalogRequestFailed)
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, maxCatalogBytes+1))
	if err != nil || len(b) > maxCatalogBytes {
		return nil, errInvalidCatalog
	}
	return b, nil
}

func retryAfter(r *http.Response) time.Duration {
	delay := catalogRetry
	const maxBackoff = 72 * time.Hour
	if r.StatusCode == http.StatusTeapot {
		delay = maxBackoff
	}
	if seconds, err := strconv.ParseUint(r.Header.Get("Retry-After"), 10, 64); err == nil {
		delay = max(catalogRetry, time.Duration(min(seconds, uint64(maxBackoff/time.Second)))*time.Second)
	} else if date, err := http.ParseTime(r.Header.Get("Retry-After")); err == nil {
		delay = min(maxBackoff, max(catalogRetry, time.Until(date)))
	}
	return delay
}

type catalogResult struct {
	body []byte
	err  error
}

// SetURLs overrides the directory and price endpoints before Run starts.
func (s *Scanner) SetURLs(catalog, stream string) {
	s.catalogURL, s.streamURL = catalog, stream
}

// Run owns polling, network connections, and cache writes until ctx ends. A
// nil callback means the scanner has no configured catalog source.
func (s *Scanner) Run(ctx context.Context) error {
	if !s.running.CompareAndSwap(false, true) {
		return errors.New("Binance Stocks scanner already running")
	}
	defer s.running.Store(false)
	if ctx.Err() != nil {
		return nil
	}
	if s.key == nil {
		<-ctx.Done()
		return nil
	}
	// Credential handling can skip loading (for example on a cleared key).
	// Install the bid cutoff before any refresh can start a stream.
	s.initBidSourceCutoff(time.Now())
	catalogURL, streamURL := s.catalogURL, s.streamURL
	bidURL, snapshotURL := s.bidURL, s.snapshotURL
	if s.catalogURL == "" && s.streamURL == "" {
		if bidURL == "" {
			bidURL = "wss://nbstream.binance.com/equity/ws"
		}
		if snapshotURL == "" {
			snapshotURL = snapshotEndpoint
		}
	}
	if catalogURL == "" {
		catalogURL = catalogEndpoint
	}
	if streamURL == "" {
		streamURL = priceEndpoint
	}
	period := s.settingsInterval
	if period <= 0 {
		period = 2 * time.Second
	}
	ticker := time.NewTicker(period)
	defer ticker.Stop()
	var snapshotTicks <-chan time.Time
	var snapshotTimer *time.Timer
	if snapshotURL != "" {
		snapshotTimer = time.NewTimer(snapshotPace)
		defer snapshotTimer.Stop()
		snapshotTicks = snapshotTimer.C
	}
	var snapshotDone <-chan snapshotResult
	var stopSnapshot context.CancelFunc
	var prohibitSnapshot bool
	var nextSnapshot, rateLimitUntil time.Time
	rememberLimit := func(err error, now time.Time) bool {
		var limited *catalogRateLimit
		if !errors.As(err, &limited) {
			return false
		}
		rateLimitUntil = maxTime(rateLimitUntil, now.Add(limited.delay))
		return true
	}
	var failures int
	var bidDone <-chan struct{}
	var stopBid context.CancelFunc
	var bidSymbols []string
	stopBids := func() {
		if stopBid != nil {
			stopBid()
			<-bidDone
			stopBid, bidDone, bidSymbols = nil, nil, nil
		}
	}
	updateBids := func() {
		if bidURL == "" || ctx.Err() != nil {
			return
		}
		s.mu.RLock()
		symbols := s.symbols // immutable catalog slice
		s.mu.RUnlock()
		if slices.Equal(symbols, bidSymbols) {
			return
		}
		stopBids()
		if len(symbols) == 0 {
			return
		}
		bidSymbols = symbols
		var linked context.Context
		linked, stopBid = context.WithCancel(ctx)
		done := make(chan struct{})
		bidDone = done
		go func(symbols []string) { defer close(done); s.runBidStreams(linked, bidURL, symbols) }(symbols)
	}
	cancelSnapshot := func() {
		if stopSnapshot != nil {
			stopSnapshot()
			result := <-snapshotDone
			rememberLimit(result.err, time.Now())
			stopSnapshot, snapshotDone = nil, nil
		}
	}
	var fetch <-chan catalogResult
	var stopFetch context.CancelFunc
	var streamDone <-chan struct{}
	var stopStream context.CancelFunc
	var activeKey, revision string
	var nextFetch, nextSave time.Time
	var dirty bool
	var cachePresent bool
	loadCache := true
	stopRead := func() {
		if stopStream != nil {
			stopStream()
			<-streamDone
			stopStream = nil
		}
	}
	cancelFetch := func() {
		if stopFetch != nil {
			stopFetch()
			result := <-fetch
			rememberLimit(result.err, time.Now())
			stopFetch = nil
			fetch = nil
		}
	}
	defer func() {
		cancelSnapshot()
		stopBids()
		cancelFetch()
		stopRead()
		if cachePresent {
			s.flushCache(time.Now())
		}
	}()

	refresh := func() {
		now := time.Now()
		key, rev, err := s.key()
		if err != nil || (key != "" && (rev == "" || !keyPattern.MatchString(key))) {
			cancelSnapshot()
			stopBids()
			cancelFetch()
			stopRead()
			activeKey, revision = "", ""
			s.setCatalogError("Binance Stocks directory settings could not be read")
			return
		}
		if key == "" {
			loadCache = false
			cancelSnapshot()
			stopBids()
			cancelFetch()
			stopRead()
			activeKey, revision = "", rev
			// Remove saved data before exposing the cleared in-memory state.
			var text string
			if s.path != "" {
				displayErr := removeCache(s.path + ".display")
				priceErr := removeCache(s.path)
				if displayErr != nil || priceErr != nil {
					text = "Binance Stocks cache could not be removed"
				}
			}
			s.clearCatalog(text)
			cachePresent, dirty = false, false
			return
		}
		if loadCache {
			loadCache = false
			if err := s.loadCache(now); err != nil {
				s.logger.Warn("could not load private Binance Stocks cache")
			}
			s.mu.RLock()
			cachePresent = s.usableCatalog(now)
			s.mu.RUnlock()
		}
		if key != activeKey || rev != revision {
			cancelSnapshot()
			stopBids()
			cancelFetch()
			stopRead()
			activeKey, revision = key, rev
			prohibitSnapshot, failures = false, 0
			s.mu.Lock()
			s.snapshotError = ""
			s.mu.Unlock()
			nextFetch = time.Time{}
			s.setCatalogError("Binance Stocks directory refresh pending")
		}
		if ctx.Err() != nil {
			return
		}
		// The key callback supplies already validated saved credentials. A
		// directory refresh is independent of the public price connection;
		// retained membership can be used while the refresh is pending/retried.
		if cachePresent && stopStream == nil {
			stopStream, streamDone = s.startStream(ctx, streamURL)
			updateBids()
		}
		if fetch == nil && !now.Before(nextFetch) && !now.Before(rateLimitUntil) {
			var attempt context.Context
			attempt, stopFetch = context.WithCancel(ctx)
			ch := make(chan catalogResult, 1)
			fetch = ch
			go func() { body, err := fetchCatalog(attempt, catalogURL, key); ch <- catalogResult{body, err} }()
		}
		if cachePresent && dirty && !now.Before(nextSave) {
			s.flushCache(now)
			nextSave = now.Add(cacheInterval)
			dirty = false
		}
	}
	startSnapshot := func() {
		now := time.Now()
		if ctx.Err() != nil || activeKey == "" || !cachePresent || snapshotDone != nil || prohibitSnapshot || now.Before(rateLimitUntil) || now.Before(nextSnapshot) {
			return
		}
		key, rev, err := s.key()
		if err != nil || key != activeKey || rev != revision {
			refresh()
			return
		}
		target := s.nextSnapshotTarget(now)
		if target.entry == nil {
			nextSnapshot = now.Add(time.Second)
			return
		}
		var reqCtx context.Context
		reqCtx, stopSnapshot = context.WithCancel(ctx)
		ch := make(chan snapshotResult, 1)
		snapshotDone = ch
		go func() {
			p, err := readSnapshot(reqCtx, snapshotURL, key, target.symbol)
			ch <- snapshotResult{target, p, err}
		}()
	}
	refresh()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			refresh()
			s.evaluate(ctx, time.Now())
			// Live prices are checkpointed periodically, including while closed.
			if stopStream != nil {
				dirty = true
			}
		case <-snapshotTicks:
			startSnapshot()
			snapshotTimer.Reset(snapshotPace)
		case result := <-snapshotDone:
			stopSnapshot()
			stopSnapshot, snapshotDone = nil, nil
			now := time.Now()
			limited := rememberLimit(result.err, now)
			key, rev, err := s.key()
			if ctx.Err() != nil || err != nil || key != activeKey || rev != revision {
				refresh()
				continue
			}
			s.applySnapshot(result, now)
			if result.err == nil {
				failures = 0
			} else if errors.Is(result.err, errSnapshotKey) {
				prohibitSnapshot = true
			} else if !limited {
				failures = min(failures+1, 6)
				nextSnapshot = now.Add(time.Second << failures)
			}
		case result := <-fetch:
			stopFetch()
			stopFetch = nil
			fetch = nil
			now := time.Now()
			if rememberLimit(result.err, now) {
				cancelSnapshot()
			}
			// Discard old-key data, but honor rate limits tied to the shared IP.
			key, rev, err := s.key()
			if err != nil || key != activeKey || rev != revision || ctx.Err() != nil {
				refresh()
				continue
			}
			if result.err == nil {
				result.err = s.replaceCatalog(result.body, now)
			}
			if result.err != nil {
				s.setCatalogError(result.err.Error())
				nextFetch = now.Add(catalogRetry)
				continue
			}
			updateBids()
			nextFetch = now.Add(catalogRefresh)
			cachePresent = true
			s.flushCache(now)
			dirty = false
			nextSave = now.Add(cacheInterval)
			if stopStream == nil {
				stopStream, streamDone = s.startStream(ctx, streamURL)
			}
		}
	}
}

func (s *Scanner) flushCache(now time.Time) {
	if err := s.saveCache(now); err != nil {
		s.logger.Warn("could not checkpoint private Binance Stocks cache")
	}
}

func (s *Scanner) setCatalogError(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.catalogError = text
}

func (s *Scanner) clearCatalog(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entries = make(map[string]*entry)
	if len(s.symbols) != 0 {
		s.catalogGeneration++
	}
	s.symbols = nil
	s.directoryListings = nil
	s.catalogAt, s.lastReceive = time.Time{}, time.Time{}
	s.snapshotCursor, s.snapshotError = 0, ""
	s.catalogError = text
}

func (s *Scanner) startStream(ctx context.Context, url string) (context.CancelFunc, <-chan struct{}) {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); s.runStream(ctx, url) }()
	return cancel, done
}

func (s *Scanner) runStream(ctx context.Context, url string) {
	const maxBackoff = 30 * time.Second
	backoff := time.Second
	for ctx.Err() == nil {
		if s.readStream(ctx, url) {
			backoff = time.Second
		}
		t := time.NewTimer(backoff)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		backoff = min(maxBackoff, backoff*2)
	}
}

func (s *Scanner) readStream(ctx context.Context, url string) (received bool) {
	const idleTimeout = 25 * time.Second
	d := websocket.Dialer{HandshakeTimeout: 8 * time.Second}
	closed := make(chan struct{})
	var stopClose func() bool
	d.NetDialContext = func(dialCtx context.Context, network, address string) (net.Conn, error) {
		conn, err := (&net.Dialer{}).DialContext(dialCtx, network, address)
		if err == nil {
			stopClose = context.AfterFunc(ctx, func() { defer close(closed); _ = conn.Close() })
		}
		return conn, err
	}
	c, _, err := d.DialContext(ctx, url, nil)
	if stopClose != nil && !stopClose() {
		<-closed
	}
	if err != nil {
		return false
	}
	defer c.Close()
	closed = make(chan struct{})
	stop := context.AfterFunc(ctx, func() { defer close(closed); _ = c.Close() })
	defer func() {
		if !stop() {
			<-closed
		}
	}()
	c.SetReadLimit(maxFrameBytes)
	s.setConnected(true)
	defer s.setConnected(false)
	for ctx.Err() == nil {
		if c.SetReadDeadline(time.Now().Add(idleTimeout)) != nil {
			return
		}
		kind, b, err := c.ReadMessage()
		if err != nil {
			return
		}
		if ctx.Err() == nil && kind == websocket.TextMessage && s.ingest(b, time.Now()) {
			received = true
		}
	}
	return
}
