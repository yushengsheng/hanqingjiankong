package stockradar

import (
	"encoding/json"
	"log/slog"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"marketwatch/internal/extreme"
)

const (
	Market        = "binance_stocks"
	Feed          = "binance-stock-price"
	Currency      = "USD"
	maxFrameBytes = 2 << 20
	FreshAge      = 20 * time.Second // maximum source age for live stock prices
)

var symbolPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9./_-]{0,23}$`)

// StatusView describes coverage, not venue trading status. Counts are disjoint.
type StatusView struct {
	MarketCapGeneration string                        `json:"market_cap_generation"`
	Config              extreme.Config                `json:"config"`
	CatalogCount        int                           `json:"catalog_count"`
	QuoteLiveCount      int                           `json:"quote_live_count"`
	SnapshotCount       int                           `json:"snapshot_count"`
	BidConnections      int                           `json:"bid_connections"`
	BidSubscribed       int                           `json:"bid_subscribed"`
	SnapshotError       string                        `json:"snapshot_error"`
	FreshCount          int                           `json:"fresh_count"`
	HistoricalCount     int                           `json:"historical_count"`
	UnavailableCount    int                           `json:"unavailable_count"`
	Connected           bool                          `json:"connected"`
	LastReceive         string                        `json:"last_receive"`
	CatalogAt           string                        `json:"catalog_at"`
	CatalogError        string                        `json:"catalog_error"`
	AlertsReady         bool                          `json:"alerts_ready"`
	Gainers             map[string][]extreme.RankItem `json:"gainers"`
	Losers              map[string][]extreme.RankItem `json:"losers"`
	BidRank             BidRankView                   `json:"bid_rank"`
	BidSourceAfter      string                        `json:"bid_source_after,omitempty"`
	Currency            string                        `json:"currency"`
}

// ListView is the matched catalog total and one sorted page.
type ListView struct {
	MarketCapView
	CatalogAt string     `json:"catalog_at"`
	Total     int        `json:"total"`
	Items     []ListItem `json:"items"`
}

type ListItem struct {
	Symbol       string      `json:"symbol"`
	MarketCapUSD json.Number `json:"market_cap_usd,omitempty"`
	Price        float64     `json:"price,omitempty"`
	QuoteTime    string      `json:"quote_time,omitempty"`
	QueriedAt    string      `json:"queried_at,omitempty"`
	PriceKind    string      `json:"price_kind,omitempty"`
	Phase        string      `json:"phase,omitempty"`
	State        string      `json:"state"`
}

type point struct {
	Time  int64   `json:"t"`
	Price float64 `json:"p"`
	Phase string  `json:"mp,omitempty"`
}

type entry struct {
	listing
	quote             point
	epoch             uint64 // connection which supplied a strictly newer, fresh price
	quoteAfter        int64  // source time must be after a catalog reactivation
	closeAt           int64  // timed close newer than the last valid price, if any
	short, long       ring
	bid               bidPoint
	bidAfter          int64 // source time must be after this listing's catalog publication
	bidShort, bidLong ring
	snapshot          bidPoint
	nextSnapshot      time.Time
	snapshotGone      bool
	bidLink           *bidStream
}

// Scanner is an independent cash-equity directory and USD price monitor.
type Scanner struct {
	running                       atomic.Bool
	catalogURL, streamURL         string
	bidURL, snapshotURL           string
	bidConnections, bidSubscribed int
	snapshotError                 string
	snapshotCursor                int
	settingsInterval              time.Duration
	path                          string
	key                           func() (string, string, error)
	config                        func() extreme.Config
	recorder                      extreme.EventRecorder
	logger                        *slog.Logger

	mu                    sync.RWMutex
	bidStartAfter         int64 // new bids must be sourced after this scanner's startup boundary
	entries               map[string]*entry
	symbols               []string
	directoryListings     []directoryListing // immutable between catalog replacements
	catalogAt             time.Time
	catalogError          string
	lastReceive           time.Time
	connected             bool
	epoch                 uint64
	cooldowns             map[string]time.Time
	cooldownOverflowUntil time.Time
	nextPrune             time.Time
	alertCursor           int
	catalogGeneration     uint64
	marketCaps            *marketCapSnapshot
	marketCapGeneration   uint64
	marketCapStatus       string
	directoryMu           sync.Mutex // never held during quote or catalog updates
	directoryOrder        *orderedDirectory
}

// New constructs a scanner without network or filesystem IO. An empty path
// disables caching. The key and config callbacks are called without scanner locks.
func New(path string, key func() (key, revision string, err error), config func() extreme.Config, recorder extreme.EventRecorder, logger *slog.Logger) *Scanner {
	if logger == nil {
		logger = slog.Default()
	}
	if config == nil {
		config = func() extreme.Config {
			c := extreme.DefaultConfig()
			c.NotifyWechat = false
			c.WebhookID = ""
			return c
		}
	}
	return &Scanner{path: path, key: key, config: config, recorder: recorder, logger: logger, entries: make(map[string]*entry), cooldowns: make(map[string]time.Time)}
}

func (s *Scanner) replaceCatalog(raw []byte, now time.Time) error {
	rows, err := parseCatalog(raw)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	nowMS := now.UnixMilli()
	entries := make(map[string]*entry, len(rows))
	symbols := make([]string, 0, len(rows))
	listings := make([]directoryListing, 0, len(rows))
	for _, r := range rows {
		e := s.entries[r.Symbol]
		if e == nil || e.Listed != r.Listed {
			e = &entry{}
			// Keep the first catalog's bootstrap behavior. After any prior
			// publication (even if the catalog was cleared), an absent or
			// replaced entry may still receive bids from an older listing.
			if s.catalogGeneration != 0 {
				e.bidAfter = nowMS
			}
		} else if r.Delisted != 0 && e.quote.Time >= r.Delisted {
			// A late cutoff can disprove a quote and its anchors even if
			// the previous directory snapshot allowed them.
			e.quote, e.epoch, e.closeAt = point{}, 0, 0
			e.short, e.long = ring{}, ring{}
		} else if e.Delisted != 0 && e.Delisted <= nowMS && (r.Delisted == 0 || nowMS < r.Delisted) {
			// Keep the old price for display only. No quote or anchor from
			// before we observed the reactivation can resume this listing.
			e.quoteAfter = nowMS
			e.closeAt = 0
			e.epoch = 0
			e.snapshot = bidPoint{}
			e.snapshotGone = false
			e.nextSnapshot = time.Time{}
			e.bidLink = nil
			e.bidShort, e.bidLong = ring{}, ring{}
			e.short, e.long = ring{}, ring{}
		}
		if r.Delisted != 0 && e.bid.At >= r.Delisted {
			e.bid, e.bidLink = bidPoint{}, nil
			e.bidShort, e.bidLong = ring{}, ring{}
		}
		if r.Delisted != 0 && e.snapshot.At >= r.Delisted {
			e.snapshot = bidPoint{}
		}
		if r.Delisted != 0 && e.closeAt >= r.Delisted {
			e.closeAt = 0
		}
		e.listing = r
		entries[r.Symbol] = e
		symbols = append(symbols, r.Symbol)
		listings = append(listings, directoryListing{r, e.quoteAfter})
	}
	s.entries, s.symbols, s.catalogAt, s.catalogError = entries, symbols, now, ""
	s.directoryListings = listings
	s.catalogGeneration++
	return nil
}

func (s *Scanner) setConnected(connected bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if connected && !s.connected {
		s.epoch++
	}
	s.connected = connected
}

func priceOK(p float64) bool { return p > 0 && !math.IsInf(p, 0) }

func normalizePhase(phase string) string {
	switch phase {
	case "C", "ON", "PRE", "O", "POST":
		return phase
	}
	return ""
}

func activePhase(p string) bool { return p != "" && p != "C" }

func (s *Scanner) ingest(raw []byte, now time.Time) bool {
	rows, ok := decodePriceFrame(raw)
	if !ok {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.connected {
		return false
	}
	s.lastReceive = now
	ms := now.UnixMilli()
	for _, row := range rows {
		if row.Time < 0 || row.Time > ms {
			continue
		}
		e := s.entries[row.Symbol]
		if e == nil || (e.Delisted != 0 && row.Time >= e.Delisted) || (row.Time != 0 && e.quoteAfter != 0 && row.Time <= e.quoteAfter) {
			continue
		}
		phase := normalizePhase(row.Phase)
		if row.Time == 0 {
			// An untimed close can restrict the current price, but provides
			// neither a new price nor a source-time ordering boundary.
			if phase == "C" {
				e.epoch = 0
				if e.quote.Time > 0 {
					e.quote.Phase = "C"
				}
			}
			continue
		}
		if row.Time < e.Listed || row.Time < e.quote.Time || row.Time < e.closeAt || (row.Time == e.closeAt && phase != "C") {
			continue
		}
		if phase == "C" {
			e.epoch = 0
			if row.Time == e.quote.Time {
				e.quote.Phase = "C"
			} else {
				// Keep the last valid price (including its snapshot phase)
				// separate in case a later listing cutoff disproves this close.
				e.closeAt = row.Time
			}
		}
		p, err := strconv.ParseFloat(row.Price, 64)
		if err != nil || !priceOK(p) {
			continue
		}
		if row.Time == e.quote.Time {
			// A repeated timestamp cannot refresh, reprice or reopen a quote.
			// An active-to-active transition doesn't invalidate its price.
			if !activePhase(phase) {
				e.epoch = 0
				if e.quote.Phase != "C" {
					e.quote.Phase = phase
				}
			}
			continue
		}
		e.quote = point{row.Time, p, phase}
		e.closeAt = 0 // a priced close at the fence, or a strictly newer price
		e.epoch = 0
		if ms-row.Time <= FreshAge.Milliseconds() && activePhase(phase) {
			e.epoch = s.epoch
			e.sampleQuote()
		}
	}
	return true
}

func (s *Scanner) state(e *entry, now int64) string {
	if e.quote.Time == 0 {
		return "unavailable"
	}
	if s.connected && e.epoch == s.epoch && e.closeAt == 0 && activePhase(e.quote.Phase) && e.quote.Time <= now && now-e.quote.Time <= FreshAge.Milliseconds() && (e.Delisted == 0 || now < e.Delisted) {
		return "fresh"
	}
	return "historical"
}

func (s *Scanner) usableCatalog(now time.Time) bool {
	// Refresh failures are surfaced in Status; they do not invalidate the
	// last validated membership. Freshness is checked on each source price.
	return len(s.symbols) != 0 && !s.catalogAt.IsZero() && !s.catalogAt.After(now)
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func (s *Scanner) Status() StatusView { return s.statusAt(time.Now()) }

func (s *Scanner) statusAt(now time.Time) StatusView {
	cfg := s.config()
	cfg.WebhookID = ""
	s.mu.RLock()
	defer s.mu.RUnlock()
	v := StatusView{Config: cfg, CatalogCount: len(s.symbols), Connected: s.connected, LastReceive: formatTime(s.lastReceive), CatalogAt: formatTime(s.catalogAt), CatalogError: s.catalogError, AlertsReady: s.alertsReady(), Currency: Currency, Gainers: make(map[string][]extreme.RankItem), Losers: make(map[string][]extreme.RankItem)}
	v.MarketCapGeneration = s.marketCaps.id()
	v.BidRank = newBidRankView()
	if s.bidStartAfter != 0 {
		v.BidSourceAfter = formatTime(time.UnixMilli(s.bidStartAfter))
	}
	for _, w := range windows {
		v.Gainers[w.name], v.Losers[w.name] = []extreme.RankItem{}, []extreme.RankItem{}
	}
	v.BidConnections, v.BidSubscribed, v.SnapshotError = s.bidConnections, s.bidSubscribed, s.snapshotError
	ms := now.UnixMilli()
	for _, e := range s.entries {
		_, kind, displayState := s.displayQuote(e, ms)
		switch displayState {
		case "fresh":
			v.FreshCount++
			if kind == liveBid {
				v.QuoteLiveCount++
				v.BidRank.add(e)
			}
		case "snapshot":
			v.SnapshotCount++
		case "historical":
			v.HistoricalCount++
		default:
			v.UnavailableCount++
		}
		if s.state(e, ms) == "fresh" {
			m := s.moves(e)
			var item extreme.RankItem
			for i, w := range windows {
				if !m[i].ok || m[i].change == 0 {
					continue
				}
				if item.Symbol == "" {
					item = rank(e, m)
				}
				item.Change = m[i].change
				if item.Change > 0 {
					v.Gainers[w.name] = insertRank(v.Gainers[w.name], item, true)
				} else {
					v.Losers[w.name] = insertRank(v.Losers[w.name], item, false)
				}
			}
		}
	}
	return v
}

func (s *Scanner) List(search string, offset, limit int) ListView {
	return s.listAt(search, offset, limit, time.Now())
}

func (s *Scanner) listAt(search string, offset, limit int, now time.Time) ListView {
	v := ListView{Items: []ListItem{}, MarketCapView: marketCapView(nil, "absent", now, 0)}
	if len(search) > 128 {
		return v
	}
	search = strings.ToUpper(strings.TrimSpace(search))
	offset = max(offset, 0)
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	// Sort and filter immutable ordering inputs outside the feed lock. Recheck
	// both generations before reading the matching mutable quote entries.
	var directory *orderedDirectory
	var matches []directoryRow
	for {
		s.mu.RLock()
		listings, caps := s.directoryListings, s.marketCaps
		generation := directoryGeneration{s.catalogGeneration, s.marketCapGeneration}
		s.mu.RUnlock()
		directory = s.orderedSymbols(listings, caps, generation)
		matches, v.Total = directory.page(search, offset, limit, matches[:0])
		s.mu.RLock()
		if generation.catalog == s.catalogGeneration && generation.caps == s.marketCapGeneration {
			v.MarketCapView = marketCapView(caps, s.marketCapStatus, now, directory.count)
			v.CatalogAt = formatTime(s.catalogAt)
			break
		}
		s.mu.RUnlock()
	}
	defer s.mu.RUnlock()
	for _, row := range matches {
		r := s.displayItem(row.symbol, s.entries[row.symbol], now.UnixMilli())
		r.MarketCapUSD = row.capUSD.number
		v.Items = append(v.Items, r)
	}
	return v
}
