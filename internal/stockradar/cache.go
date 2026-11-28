package stockradar

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"
)

const (
	cacheVersion = 1
	cacheLimit   = 16 << 20
	// Keep the 24h anchors needed in the next hour and the latest sample.
	// Restart intentionally discards continuous intraday history.
	cacheSamples = 16
)

var errInvalidCache = errors.New("invalid or unsafe Binance Stocks cache")

type cacheRow struct {
	Listing    listing          `json:"listing"`
	Quote      point            `json:"quote,omitempty"`
	QuoteAfter int64            `json:"quote_after,omitempty"`
	CloseAt    int64            `json:"close_at,omitempty"`
	Anchors    [][2]json.Number `json:"anchors,omitempty"`
}

type cacheSnapshot struct {
	Version   int        `json:"version"`
	CatalogAt int64      `json:"catalog_at"`
	Rows      []cacheRow `json:"rows"`
}

func (s *Scanner) snapshot(now time.Time) cacheSnapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	p := cacheSnapshot{Version: cacheVersion, Rows: make([]cacheRow, 0, len(s.symbols))}
	if !s.catalogAt.IsZero() {
		p.CatalogAt = s.catalogAt.UnixMilli()
	}
	from := now.Add(-24*time.Hour - longTolerance).UnixMilli()
	to := now.Add(-23 * time.Hour).UnixMilli()
	nowMS := now.UnixMilli()
	for _, name := range s.symbols {
		e := s.entries[name]
		r := cacheRow{Listing: e.listing, Quote: e.quote, QuoteAfter: e.quoteAfter, CloseAt: e.closeAt}
		n := len(e.long.data)
		add := func(sample sample) {
			r.Anchors = append(r.Anchors, [2]json.Number{json.Number(strconv.FormatInt(sample.stamp, 10)), json.Number(strconv.FormatFloat(sample.price, 'g', -1, 64))})
		}
		i := sort.Search(n, func(i int) bool { return e.long.at(i).millis() >= from })
		for ; i < n; i++ {
			sample := e.long.at(i)
			if sample.millis() >= to {
				break
			}
			add(sample)
		}
		if i < n {
			latest := e.long.at(n - 1)
			if latest.millis() <= nowMS {
				add(latest)
			}
		}
		p.Rows = append(p.Rows, r)
	}
	return p
}

func (s *Scanner) saveCache(now time.Time) error {
	if err := s.savePriceCache(now); err != nil {
		return err
	}
	return s.saveDisplayCache()
}

func (s *Scanner) savePriceCache(now time.Time) error {
	if s.path == "" {
		return nil
	}
	p := s.snapshot(now)
	if len(p.Rows) == 0 {
		if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	return writeCache(s.path, cacheLimit, p)
}

func writeCache(path string, limit int64, p any) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".binance-stocks-cache-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	w := bufio.NewWriterSize(f, 64<<10)
	if err = json.NewEncoder(w).Encode(p); err != nil {
		return err
	}
	if err = w.Flush(); err != nil {
		return err
	}
	st, err := f.Stat()
	if err != nil || st.Size() > limit {
		return errInvalidCache
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func (s *Scanner) loadCache(now time.Time) error {
	s.initBidSourceCutoff(now)
	if err := s.loadPriceCache(now); err != nil {
		return err
	}
	return s.loadDisplayCache(now)
}

func (s *Scanner) loadPriceCache(now time.Time) error {
	if s.path == "" {
		return nil
	}
	st, err := os.Lstat(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > cacheLimit {
		return errInvalidCache
	}
	f, err := os.Open(s.path)
	if err != nil {
		return errInvalidCache
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(st, actual) || actual.Mode().Perm() != 0600 || actual.Size() > cacheLimit {
		return errInvalidCache
	}
	limited := &io.LimitedReader{R: f, N: cacheLimit + 1}
	p, ok := decodeCache(limited)
	if !ok || limited.N == 0 || p.Version != cacheVersion || p.CatalogAt <= 0 || p.CatalogAt > now.UnixMilli() || len(p.Rows) == 0 {
		return errInvalidCache
	}
	entries := make(map[string]*entry, len(p.Rows))
	symbols := make([]string, 0, len(p.Rows))
	listings := make([]directoryListing, 0, len(p.Rows))
	cutoff := now.Add(-24*time.Hour - longTolerance).UnixMilli()
	for _, r := range p.Rows {
		l, q := r.Listing, r.Quote
		if !symbolPattern.MatchString(l.Symbol) || l.Listed < 0 || l.Delisted < 0 || (len(symbols) > 0 && symbols[len(symbols)-1] >= l.Symbol) {
			return errInvalidCache
		}
		if q.Time == 0 {
			if q.Price != 0 || q.Phase != "" || len(r.Anchors) != 0 {
				return errInvalidCache
			}
		} else if q.Time < 0 || q.Time < l.Listed || (l.Delisted != 0 && q.Time >= l.Delisted) || q.Time > now.UnixMilli() || !priceOK(q.Price) || q.Phase != normalizePhase(q.Phase) {
			return errInvalidCache
		}
		if r.QuoteAfter < 0 || r.QuoteAfter > p.CatalogAt {
			return errInvalidCache
		}
		if r.CloseAt != 0 && (r.CloseAt <= q.Time || r.CloseAt <= r.QuoteAfter || r.CloseAt < l.Listed || (l.Delisted != 0 && r.CloseAt >= l.Delisted) || r.CloseAt > now.UnixMilli()) {
			return errInvalidCache
		}
		e := &entry{listing: l, quote: q, quoteAfter: r.QuoteAfter, closeAt: r.CloseAt}
		var prev int64
		for _, a := range r.Anchors {
			stamp, err1 := a[0].Int64()
			price, err2 := a[1].Float64()
			ms, phase := stamp>>3, stamp&7
			if err1 != nil || err2 != nil || phase < 1 || phase > 4 || ms <= prev || ms <= r.QuoteAfter || ms < l.Listed || ms > q.Time || !priceOK(price) {
				return errInvalidCache
			}
			prev = ms
			if ms >= cutoff {
				e.long.add(sample{stamp, price}, longStep, 291)
			}
		}
		entries[l.Symbol] = e
		symbols = append(symbols, l.Symbol)
		listings = append(listings, directoryListing{l, r.QuoteAfter})
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.catalogAt.IsZero() {
		s.entries, s.symbols, s.catalogAt = entries, symbols, time.UnixMilli(p.CatalogAt).UTC()
		s.directoryListings = listings
		s.catalogGeneration++
	}
	return nil
}

func decodeCache(r io.Reader) (p cacheSnapshot, ok bool) {
	d := json.NewDecoder(r)
	d.UseNumber()
	if !cacheObject(d, func(key string) bool {
		switch key {
		case "version":
			var version int64
			if !cacheScalar(d, &version) || version != cacheVersion {
				return false
			}
			p.Version = int(version)
			return true
		case "catalog_at":
			return cacheScalar(d, &p.CatalogAt)
		case "rows":
			if !cacheDelim(d, '[') {
				return false
			}
			for d.More() {
				if len(p.Rows) == maxSymbols {
					return false
				}
				row, ok := decodeCacheRow(d)
				if !ok {
					return false
				}
				p.Rows = append(p.Rows, row)
			}
			return cacheDelim(d, ']')
		default:
			return false
		}
	}) {
		return cacheSnapshot{}, false
	}
	if _, err := d.Token(); err != io.EOF {
		return cacheSnapshot{}, false
	}
	return p, true
}

func decodeCacheRow(d *json.Decoder) (row cacheRow, ok bool) {
	ok = cacheObject(d, func(key string) bool {
		switch key {
		case "listing":
			l := &row.Listing
			return cacheScalars(d, map[string]any{
				"symbol": &l.Symbol, "listingTime": &l.Listed, "delistingTime": &l.Delisted,
				"tradability": &l.Tradability, "overnightSupported": &l.Overnight, "extendedSession": &l.Extended,
			})
		case "quote":
			q := &row.Quote
			return cacheScalars(d, map[string]any{"t": &q.Time, "p": &q.Price, "mp": &q.Phase})
		case "quote_after":
			return cacheScalar(d, &row.QuoteAfter)
		case "close_at":
			return cacheScalar(d, &row.CloseAt)
		case "anchors":
			if !cacheDelim(d, '[') {
				return false
			}
			for d.More() {
				if len(row.Anchors) == cacheSamples {
					return false
				}
				var anchor [2]json.Number
				if !cacheDelim(d, '[') || !cacheScalar(d, &anchor[0]) || !cacheScalar(d, &anchor[1]) || !cacheDelim(d, ']') {
					return false
				}
				row.Anchors = append(row.Anchors, anchor)
			}
			return cacheDelim(d, ']')
		default:
			return false
		}
	})
	return row, ok
}

func cacheObject(d *json.Decoder, field func(string) bool) bool {
	if !cacheDelim(d, '{') {
		return false
	}
	seen := make(map[string]bool)
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || seen[key] || !field(key) {
			return false
		}
		seen[key] = true
	}
	return cacheDelim(d, '}')
}

func cacheDelim(d *json.Decoder, want json.Delim) bool {
	t, err := d.Token()
	return err == nil && t == want
}

func cacheScalars(d *json.Decoder, fields map[string]any) bool {
	return cacheObject(d, func(key string) bool {
		dst, ok := fields[key]
		return ok && cacheScalar(d, dst)
	})
}

func cacheScalar(d *json.Decoder, dst any) bool {
	t, err := d.Token()
	if err != nil {
		return false
	}
	switch dst := dst.(type) {
	case *string:
		v, ok := t.(string)
		*dst = v
		return ok
	case *bool:
		v, ok := t.(bool)
		*dst = v
		return ok
	case *json.Number:
		v, ok := t.(json.Number)
		*dst = v
		return ok
	case *int64:
		if v, ok := t.(json.Number); ok {
			*dst, err = v.Int64()
			return err == nil
		}
	case *float64:
		if v, ok := t.(json.Number); ok {
			*dst, err = v.Float64()
			return err == nil
		}
	}
	return false
}
