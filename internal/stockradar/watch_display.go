package stockradar

import "time"

// WatchDisplayItem is a directory reference, never an observation or alert input.
// It preserves the directory's price kind, state and distinct timestamp meanings.
type WatchDisplayItem struct {
	ListItem
	DisplayOnly bool `json:"display_only"`
}

// DisplaySymbols looks up literal watchlist members in O(len(symbols)) time. It
// does not scan, sort, paginate, fetch quotes, or change any scanner state.
func (s *Scanner) DisplaySymbols(symbols []string) []WatchDisplayItem {
	return s.displaySymbolsAt(symbols, time.Now())
}

func (s *Scanner) displaySymbolsAt(symbols []string, now time.Time) []WatchDisplayItem {
	s.mu.RLock()
	defer s.mu.RUnlock()
	rows := make([]WatchDisplayItem, 0, len(symbols))
	for _, symbol := range symbols {
		var e *entry
		if symbolPattern.MatchString(symbol) {
			e = s.entries[symbol]
		}
		rows = append(rows, WatchDisplayItem{ListItem: s.displayItem(symbol, e, now.UnixMilli()), DisplayOnly: true})
	}
	return rows
}

// displayItem requires s.mu. Both the paginated directory and the watchlist
// use this single projection so no timestamp or price-selection rule diverges.
func (s *Scanner) displayItem(symbol string, e *entry, now int64) ListItem {
	r := ListItem{Symbol: symbol, State: "unavailable"}
	if e == nil {
		return r
	}
	p, kind, state := s.displayQuote(e, now)
	r.State, r.Price = state, p.Price
	if p.At > 0 {
		stamp := formatTime(time.UnixMilli(p.At))
		switch kind {
		case displaySnapshot:
			r.PriceKind, r.QueriedAt = "bid", stamp
		case liveBid, historicalBid:
			r.PriceKind, r.QuoteTime = "bid", stamp
		case displayPrice:
			r.PriceKind, r.QuoteTime, r.Phase = "price", stamp, e.quote.Phase
			if e.closeAt != 0 {
				r.Phase = "C"
			}
		}
	}
	return r
}
