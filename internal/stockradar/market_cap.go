package stockradar

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"time"
)

const marketCapNumberLimit = 128 // bytes per JSON number, including any exponent

// A successfully validated snapshot and its map are immutable after publication.
type marketCapSnapshot struct {
	source     string
	at         time.Time
	usd        map[string]marketCapUSD
	generation string
}

type marketCapUSD struct {
	number    json.Number // original JSON numeric token; empty means missing
	magnitude int         // decimal point position relative to the first significant digit
	digits    string      // significant digits, without leading or trailing zeros
}

// parseMarketCapUSD takes an already validated JSON number token. Float64 is
// used only to keep the existing finite positive range for UI clients.
func parseMarketCapUSD(raw string) (marketCapUSD, bool) {
	if len(raw) > marketCapNumberLimit {
		return marketCapUSD{}, false
	}
	if display, err := strconv.ParseFloat(raw, 64); err != nil || display <= 0 {
		return marketCapUSD{}, false
	}
	var exponent int64
	mantissa := raw
	if e := strings.IndexAny(raw, "eE"); e >= 0 {
		var err error
		exponent, err = strconv.ParseInt(raw[e+1:], 10, 16)
		if err != nil {
			return marketCapUSD{}, false
		}
		mantissa = raw[:e]
	}
	point := strings.IndexByte(mantissa, '.')
	if point < 0 {
		point = len(mantissa)
	} else {
		mantissa = mantissa[:point] + mantissa[point+1:]
	}
	digits := strings.TrimLeft(mantissa, "0")
	return marketCapUSD{
		number:    json.Number(raw),
		magnitude: point + int(exponent) - (len(mantissa) - len(digits)),
		digits:    strings.TrimRight(digits, "0"),
	}, true
}

func (a marketCapUSD) compare(b marketCapUSD) int {
	if a.number == "" || b.number == "" {
		// An empty token (no cap) is less than every known cap.
		return cmp.Compare(a.number, b.number)
	}
	if c := cmp.Compare(a.magnitude, b.magnitude); c != 0 {
		return c
	}
	// Within one magnitude, compare aligned digits lexically. Once trailing
	// zeros are trimmed, a proper prefix is strictly smaller.
	return cmp.Compare(a.digits, b.digits)
}

// MarketCapView describes the imported snapshot, independently of price data.
type MarketCapView struct {
	MarketCapGeneration string `json:"market_cap_generation"`
	MarketCapStatus     string `json:"market_cap_status"`
	MarketCapSource     string `json:"market_cap_source,omitempty"`
	MarketCapAt         string `json:"market_cap_at,omitempty"`
	MarketCapCount      int    `json:"market_cap_count"`
	MarketCapError      string `json:"market_cap_error,omitempty"`
}

func (s *marketCapSnapshot) id() string {
	if s == nil {
		return "none"
	}
	return s.generation
}

func marketCapView(caps *marketCapSnapshot, status string, now time.Time, count int) MarketCapView {
	v := MarketCapView{MarketCapGeneration: caps.id(), MarketCapStatus: status, MarketCapCount: count}
	if v.MarketCapStatus == "" {
		v.MarketCapStatus = "absent"
	}
	if status == "invalid" {
		v.MarketCapError = "invalid_market_cap_snapshot"
	}
	if caps != nil {
		v.MarketCapSource, v.MarketCapAt = caps.source, formatTime(caps.at)
		v.MarketCapStatus = "ready"
		if status == "invalid" || !now.Before(caps.at.Add(7*24*time.Hour)) || now.Before(caps.at) {
			v.MarketCapStatus = "stale"
		}
	}
	return v
}

type directoryGeneration struct{ catalog, caps uint64 }

type directoryListing struct {
	listing
	reactivatedAt int64
}

// Exact ticker equality is not enough if the provider's as-of time cannot
// belong to the observed listing (e.g. a reused ticker).
func (l directoryListing) capAt(ms int64) bool {
	return (l.Listed == 0 || ms >= l.Listed) && (l.Delisted == 0 || ms < l.Delisted) && (l.reactivatedAt == 0 || ms >= l.reactivatedAt)
}

type directoryRow struct {
	symbol string
	capUSD marketCapUSD
}

type orderedDirectory struct {
	generation directoryGeneration
	rows       []directoryRow
	count      int
}

func (order *orderedDirectory) page(search string, offset, limit int, matches []directoryRow) ([]directoryRow, int) {
	if search == "" {
		offset = min(offset, len(order.rows))
		return order.rows[offset:min(offset+limit, len(order.rows))], len(order.rows)
	}
	total := 0
	for _, row := range order.rows {
		if !strings.Contains(row.symbol, search) {
			continue
		}
		total++
		if total > offset && len(matches) < limit {
			matches = append(matches, row)
		}
	}
	return matches, total
}

func (s *Scanner) orderedSymbols(listings []directoryListing, caps *marketCapSnapshot, generation directoryGeneration) *orderedDirectory {
	s.directoryMu.Lock()
	defer s.directoryMu.Unlock()
	if old := s.directoryOrder; old != nil && old.generation == generation {
		return old
	}
	order := &orderedDirectory{generation: generation, rows: make([]directoryRow, 0, len(listings))}
	for _, l := range listings {
		row := directoryRow{symbol: l.Symbol}
		if caps != nil && l.capAt(caps.at.UnixMilli()) {
			if usd := caps.usd[l.Symbol]; usd.number != "" {
				row.capUSD = usd
				order.count++
			}
		}
		order.rows = append(order.rows, row)
	}
	if order.count != 0 {
		slices.SortFunc(order.rows, func(a, b directoryRow) int {
			if delta := b.capUSD.compare(a.capUSD); delta != 0 {
				return delta
			}
			return cmp.Compare(a.symbol, b.symbol)
		})
	}
	s.directoryOrder = order
	return order
}
