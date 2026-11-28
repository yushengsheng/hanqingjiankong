package stockradar

import (
	"bytes"
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"io"
)

type priceRow struct {
	Symbol string `json:"s"`
	Price  string `json:"p"`
	Time   int64  `json:"t"`
	Phase  string `json:"mp"`
}

// Decode the envelope separately: reject duplicate envelope members, but keep
// valid rows when a neighboring record has ambiguous keys or invalid types.
func decodePriceFrame(raw []byte) ([]priceRow, bool) {
	if len(raw) > maxFrameBytes {
		return nil, false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return nil, false
	}
	seen := make(map[string]struct{})
	var event string
	var rows []priceRow
	for d.More() {
		t, err := d.Token()
		name, ok := t.(string)
		if err != nil || !ok {
			return nil, false
		}
		if _, duplicate := seen[name]; duplicate {
			return nil, false
		}
		seen[name] = struct{}{}
		switch name {
		case "e":
			if d.Decode(&event) != nil || event != "price" {
				return nil, false
			}
		case "rates":
			if t, err := d.Token(); err != nil || t != json.Delim('[') {
				return nil, false
			}
			var value json.RawMessage
			for n := 0; d.More(); n++ {
				if n == maxSymbols || d.Decode(&value) != nil {
					return nil, false
				}
				var row priceRow
				// v2 uses exact field names and rejects duplicate names (even
				// escaped aliases). T isn't the source time of this stream.
				if jsonv2.Unmarshal(value, &row) == nil && row.Symbol != "" {
					rows = append(rows, row)
				}
			}
			if t, err := d.Token(); err != nil || t != json.Delim(']') {
				return nil, false
			}
		default:
			var ignored json.RawMessage
			if d.Decode(&ignored) != nil {
				return nil, false
			}
		}
	}
	if _, ok := seen["rates"]; !ok || event != "price" {
		return nil, false
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return nil, false
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, false
	}
	return rows, true
}
