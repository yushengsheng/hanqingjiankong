package stockradar

import (
	"encoding/json/jsontext"
	jsonv2 "encoding/json/v2"
	"errors"
	"io"
	"os"
	"time"
)

const displayCacheLimit = 4 << 20

// Separate optional extension so rollbacks read the original catalog, prices
// and alert history without knowing about bid/snapshot fields.
type displayCacheRow struct {
	Symbol       string   `json:"symbol"`
	Listed       int64    `json:"listed"`
	After        int64    `json:"after"`
	Bid          bidPoint `json:"bid,omitzero"`
	Snapshot     bidPoint `json:"snapshot,omitzero"`
	SnapshotGone bool     `json:"snapshot_gone,omitempty"`
}

func (s *Scanner) saveDisplayCache() error {
	if s.path == "" {
		return nil
	}
	s.mu.RLock()
	rows := make([]displayCacheRow, 0)
	for _, sym := range s.symbols {
		e := s.entries[sym]
		if e.bid.At != 0 || e.snapshot.At != 0 {
			rows = append(rows, displayCacheRow{sym, e.Listed, e.quoteAfter, e.bid, e.snapshot, e.snapshotGone})
		}
	}
	s.mu.RUnlock()
	if len(rows) == 0 {
		return removeCache(s.path + ".display")
	}
	return writeCache(s.path+".display", displayCacheLimit, rows)
}

func removeCache(path string) error {
	err := os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (s *Scanner) loadDisplayCache(now time.Time) error {
	if s.path == "" {
		return nil
	}
	path := s.path + ".display"
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > displayCacheLimit {
		return errInvalidCache
	}
	f, err := os.Open(path)
	if err != nil {
		return errInvalidCache
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(st, actual) || actual.Mode().Perm() != 0600 || actual.Size() > displayCacheLimit {
		return errInvalidCache
	}
	limit := &io.LimitedReader{R: f, N: displayCacheLimit + 1}
	d := jsontext.NewDecoder(limit)
	if tok, err := d.ReadToken(); err != nil || tok.Kind() != '[' {
		return errInvalidCache
	}
	rows := make([]displayCacheRow, 0)
	for d.PeekKind() != ']' {
		if len(rows) == maxSymbols {
			return errInvalidCache
		}
		var row displayCacheRow
		if jsonv2.UnmarshalDecode(d, &row, jsonv2.RejectUnknownMembers(true)) != nil {
			return errInvalidCache
		}
		rows = append(rows, row)
	}
	if _, err := d.ReadToken(); err != nil {
		return errInvalidCache
	}
	if _, err := d.ReadToken(); err != io.EOF || limit.N == 0 {
		return errInvalidCache
	}

	valid := func(p bidPoint, before, after int64) bool {
		if p.At == 0 {
			return p.Price == 0
		}
		return p.At > 0 && p.At >= after && p.At <= before && priceOK(p.Price)
	}
	prev := ""
	ms := now.UnixMilli()
	for _, r := range rows {
		if !symbolPattern.MatchString(r.Symbol) || r.Symbol <= prev || r.Listed < 0 || r.After < 0 || r.After > ms || !valid(r.Bid, ms, r.Listed) || !valid(r.Snapshot, ms, r.Listed) {
			return errInvalidCache
		}
		prev = r.Symbol
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range rows {
		e := s.entries[r.Symbol]
		if e == nil || e.Listed != r.Listed || e.quoteAfter != r.After {
			continue
		}
		if r.Bid.At > e.bid.At && (e.Delisted == 0 || r.Bid.At < e.Delisted) {
			e.bid = r.Bid
		}
		if r.Snapshot.At > e.snapshot.At && r.Snapshot.At > e.quoteAfter && (e.Delisted == 0 || r.Snapshot.At < e.Delisted) {
			e.snapshot, e.snapshotGone = r.Snapshot, r.SnapshotGone
			e.nextSnapshot = time.UnixMilli(r.Snapshot.At).Add(snapshotRefresh)
		}
	}
	return nil
}
