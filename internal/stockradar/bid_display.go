package stockradar

import (
	"time"
)

type bidPoint struct {
	At    int64   `json:"t"`
	Price float64 `json:"p"`
}

type displayKind uint8

const (
	noDisplayQuote displayKind = iota
	liveBid
	historicalBid
	displaySnapshot
	displayPrice
	snapshotAge = 15 * time.Minute
)

// Without a persisted bid listing fence, source times from before startup
// cannot establish live bids or anchors, regardless of cache contents.
func (s *Scanner) initBidSourceCutoff(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.bidStartAfter == 0 {
		s.bidStartAfter = now.UnixMilli()
	}
}

// Holding the scanner lock protects link liveness and listing identity. This
// buy-one series never touches original price anchors or alert cooldowns.
func (s *Scanner) ingestBid(symbol string, bid float64, sourceMS int64, link *bidStream, now time.Time) {
	ms := now.UnixMilli()
	if sourceMS <= 0 || sourceMS > ms || !priceOK(bid) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e := s.entries[symbol]
	if e == nil || link == nil || !link.active || sourceMS <= e.bid.At || sourceMS < e.Listed || sourceMS <= max(s.bidStartAfter, e.quoteAfter, e.bidAfter) || (e.Delisted != 0 && sourceMS >= e.Delisted) {
		return
	}
	e.bid, e.bidLink = bidPoint{sourceMS, bid}, link
	if e.liveBid(ms) {
		p := sample{sourceMS << 3, bid}
		e.bidShort.add(p, shortStep, 13)
		e.bidLong.add(p, longStep, 291)
	}
}

func (e *entry) liveBid(now int64) bool {
	return e.bidLink != nil && e.bidLink.active && e.bid.At > 0 && e.bid.At <= now && now-e.bid.At <= FreshAge.Milliseconds() && (e.Delisted == 0 || now < e.Delisted)
}

func (s *Scanner) displayQuote(e *entry, now int64) (bidPoint, displayKind, string) {
	if e.liveBid(now) {
		return e.bid, liveBid, "fresh"
	}
	if !e.snapshotGone && e.snapshot.At > 0 && e.snapshot.At <= now && now-e.snapshot.At <= snapshotAge.Milliseconds() && (e.Delisted == 0 || now < e.Delisted) {
		return e.snapshot, displaySnapshot, "snapshot"
	}
	// Never compare a snapshot's local lookup time with market time. Prefer
	// the latest timestamped value and retain the last snapshot only when no
	// timestamped value exists. Reconnect never refreshes historical bids.
	if e.bid.At > e.quote.Time && e.bid.At <= now {
		return e.bid, historicalBid, "historical"
	}
	if e.quote.Time > 0 && e.quote.Time <= now {
		return bidPoint{e.quote.Time, e.quote.Price}, displayPrice, s.state(e, now)
	}
	if e.snapshot.At > 0 && e.snapshot.At <= now {
		return e.snapshot, displaySnapshot, "historical"
	}
	return bidPoint{}, noDisplayQuote, "unavailable"
}
