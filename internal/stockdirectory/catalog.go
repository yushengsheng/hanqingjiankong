// Package stockdirectory validates the complete Binance Stocks exchangeInfo directory.
package stockdirectory

import (
	"encoding/json"
	"errors"
	"io"
	"regexp"
	"sort"
	"strings"
)

const (
	MaxBytes   = 16 << 20
	MaxSymbols = 16384
)

// ErrInvalid deliberately excludes upstream values and transport errors.
var ErrInvalid = errors.New("invalid or incomplete Binance Stocks directory")

var symbolPattern = regexp.MustCompile(`^[A-Z0-9][A-Z0-9./_-]{0,23}$`)

// Listing is the recognized metadata for one exact exchange symbol.
type Listing struct {
	Symbol      string `json:"symbol"`
	Listed      int64  `json:"listingTime,omitempty"`
	Delisted    int64  `json:"delistingTime,omitempty"`
	Tradability string `json:"tradability,omitempty"`
	Overnight   bool   `json:"overnightSupported,omitempty"`
	Extended    bool   `json:"extendedSession,omitempty"`
}

// Parse reads one complete directory and returns unique listings sorted by their
// unmodified symbols. It never returns a partial directory. Byte and record
// limits are independent: a small response can contain too many records.
func Parse(r io.Reader) ([]Listing, error) {
	checked := &directoryReader{r: r}
	limited := &io.LimitedReader{R: checked, N: MaxBytes + 1}
	d := json.NewDecoder(limited)
	d.UseNumber()
	var rows []Listing
	var counts [3]int64
	var seen uint8
	ok := object(d, func(key string) bool {
		switch key {
		case "symbols":
			if !first(&seen, 1) || !delim(d, '[') {
				return false
			}
			for d.More() {
				if len(rows) == MaxSymbols {
					return false
				}
				row, ok := listing(d)
				if !ok {
					return false
				}
				rows = append(rows, row)
			}
			return delim(d, ']')
		case "total", "totalCount", "totalElements":
			i := 0
			if key == "totalCount" {
				i = 1
			} else if key == "totalElements" {
				i = 2
			}
			if !first(&seen, 2<<i) || !scalar(d, &counts[i], false) {
				return false
			}
			return counts[i] > 0 && counts[i] <= MaxSymbols
		case "hasMore":
			var more bool
			return first(&seen, 16) && scalar(d, &more, false) && !more
		case "nextPageToken", "nextCursor":
			bit := uint8(32)
			if key == "nextCursor" {
				bit = 64
			}
			var cursor string
			return first(&seen, bit) && scalar(d, &cursor, true) && cursor == ""
		case "code":
			return false // Binance error envelope, even with HTTP 200.
		default:
			// Do not treat malformed spellings of completeness signals as
			// harmless extensions. Never accept them as canonical fields.
			switch strings.ToLower(key) {
			case "symbols", "total", "totalcount", "totalelements", "hasmore", "nextpagetoken", "nextcursor", "code":
				return false
			}
			return skipValue(d)
		}
	})
	if !ok || len(rows) == 0 {
		return nil, ErrInvalid
	}
	if _, err := d.Token(); err != io.EOF || limited.N == 0 || checked.failed {
		return nil, ErrInvalid
	}
	for _, count := range counts {
		if count != 0 && count != int64(len(rows)) {
			return nil, ErrInvalid
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].Symbol < rows[j].Symbol })
	for i := 1; i < len(rows); i++ {
		if rows[i-1].Symbol == rows[i].Symbol {
			return nil, ErrInvalid
		}
	}
	return rows, nil
}

// A decoder may consume complete tokens from the same Read that reports an
// error. Remember that error even if a later read returns a clean EOF.
type directoryReader struct {
	r      io.Reader
	failed bool
}

func (r *directoryReader) Read(p []byte) (int, error) {
	n, err := r.r.Read(p)
	if err != nil && err != io.EOF {
		r.failed = true
	}
	return n, err
}

func listing(d *json.Decoder) (row Listing, ok bool) {
	var seen uint8
	ok = object(d, func(key string) bool {
		switch key {
		case "symbol":
			return first(&seen, 1) && scalar(d, &row.Symbol, false) && symbolPattern.MatchString(row.Symbol)
		case "listingTime":
			return first(&seen, 2) && scalar(d, &row.Listed, true) && row.Listed >= 0
		case "delistingTime":
			return first(&seen, 4) && scalar(d, &row.Delisted, true) && row.Delisted >= 0
		case "tradability":
			return first(&seen, 8) && scalar(d, &row.Tradability, true)
		case "overnightSupported":
			return first(&seen, 16) && scalar(d, &row.Overnight, true)
		case "extendedSession":
			return first(&seen, 32) && scalar(d, &row.Extended, true)
		default:
			return skipValue(d)
		}
	})
	// Unknown values neither exclude a member nor imply trading eligibility.
	switch row.Tradability {
	case "BUY_SELL", "BUY", "SELL", "NONE":
	default:
		row.Tradability = ""
	}
	return row, ok && seen&1 != 0
}

func first(seen *uint8, bit uint8) bool {
	if *seen&bit != 0 {
		return false
	}
	*seen |= bit
	return true
}

func delim(d *json.Decoder, want json.Delim) bool {
	t, err := d.Token()
	return err == nil && t == want
}

func object(d *json.Decoder, field func(string) bool) bool {
	if !delim(d, '{') {
		return false
	}
	for d.More() {
		t, err := d.Token()
		key, ok := t.(string)
		if err != nil || !ok || !field(key) {
			return false
		}
	}
	return delim(d, '}')
}

func scalar(d *json.Decoder, dst any, nullable bool) bool {
	t, err := d.Token()
	if err != nil || t == nil {
		return err == nil && nullable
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
	case *int64:
		if v, ok := t.(json.Number); ok {
			*dst, err = v.Int64()
			return err == nil
		}
	}
	return false
}

// Skip a forward-compatible field without materializing a nested object, map
// or slice. Like encoding/json, bound the nesting of an individual value.
func skipValue(d *json.Decoder) bool {
	depth := 0
	for {
		t, err := d.Token()
		if err != nil {
			return false
		}
		switch t {
		case json.Delim('['), json.Delim('{'):
			depth++
			if depth > 10000 {
				return false
			}
		case json.Delim(']'), json.Delim('}'):
			depth--
		}
		if depth <= 0 {
			return depth == 0
		}
	}
}
