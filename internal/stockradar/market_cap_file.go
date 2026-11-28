package stockradar

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/jsontext"
	"errors"
	"io"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const (
	marketCapFileLimit = 2 << 20
	marketCapPoll      = time.Minute
)

var errInvalidMarketCaps = errors.New("invalid market cap snapshot")

// time.Parse accepts single-digit hours, comma decimals and timezone overflow.
var marketCapTimestamp = regexp.MustCompile(`^[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\.[0-9]{1,9})?(Z|[+-]([01][0-9]|2[0-3]):[0-5][0-9])$`)

// RunMarketCaps polls the operator-owned file; it makes no network requests
// and never writes to the file. Exactly one worker owns a scanner's import.
func (s *Scanner) RunMarketCaps(ctx context.Context, path string) {
	if path == "" || ctx.Err() != nil {
		return
	}
	ticker := time.NewTicker(marketCapPoll)
	defer ticker.Stop()
	for ctx.Err() == nil {
		s.refreshMarketCaps(path, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Scanner) refreshMarketCaps(path string, now time.Time) {
	raw, err := readMarketCapFile(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		s.publishMarketCaps(nil, "absent")
	case err != nil:
		s.publishMarketCaps(nil, "invalid")
	default:
		hash := sha256.Sum256(raw)
		generation := hex.EncodeToString(hash[:])
		s.mu.RLock()
		current := s.marketCaps
		s.mu.RUnlock()
		if current != nil && current.generation == generation {
			s.publishMarketCaps(current, "ready")
			return
		}
		caps, err := decodeMarketCapFile(raw, now)
		if err != nil {
			s.publishMarketCaps(nil, "invalid")
			return
		}
		caps.generation = generation
		s.publishMarketCaps(caps, "ready")
	}
}

func (s *Scanner) publishMarketCaps(caps *marketCapSnapshot, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if status != "invalid" && caps.id() != s.marketCaps.id() {
		s.marketCaps = caps
		s.marketCapGeneration++
	}
	s.marketCapStatus = status
}

func readMarketCapFile(path string) ([]byte, error) {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil || st.Mode() != 0o600 || st.Size() > marketCapFileLimit {
		return nil, errInvalidMarketCaps
	}
	// Protect the race between stat and open: never follow a substituted
	// symlink or block opening a substituted FIFO.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errInvalidMarketCaps
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(st, actual) || actual.Mode() != 0o600 || actual.Size() > marketCapFileLimit {
		return nil, errInvalidMarketCaps
	}
	raw, err := io.ReadAll(io.LimitReader(f, marketCapFileLimit+1))
	if err != nil || len(raw) > marketCapFileLimit || int64(len(raw)) != actual.Size() {
		return nil, errInvalidMarketCaps
	}
	// Operator publishes by rename. Do not accept an observed in-place edit.
	end, err := f.Stat()
	if err != nil || end.Mode() != actual.Mode() || end.Size() != actual.Size() || !end.ModTime().Equal(actual.ModTime()) {
		return nil, errInvalidMarketCaps
	}
	return raw, nil
}

func decodeMarketCapFile(raw []byte, now time.Time) (*marketCapSnapshot, error) {
	// jsontext rejects duplicate members and invalid UTF-8 by default. Read
	// the rows token by token to bound the number allocated in the snapshot.
	d := jsontext.NewDecoder(bytes.NewReader(raw))
	read := func(kind jsontext.Kind) (jsontext.Token, bool) {
		t, err := d.ReadToken()
		return t, err == nil && t.Kind() == kind
	}
	if _, ok := read('{'); !ok {
		return nil, errInvalidMarketCaps
	}
	s := &marketCapSnapshot{}
	var version int64
	for d.PeekKind() != '}' {
		key, ok := read('"')
		if !ok {
			return nil, errInvalidMarketCaps
		}
		switch key.String() {
		case "version":
			t, ok := read('0')
			if !ok {
				return nil, errInvalidMarketCaps
			}
			var err error
			version, err = t.Int()
			if err != nil || version != 1 {
				return nil, errInvalidMarketCaps
			}
		case "source":
			t, ok := read('"')
			if !ok {
				return nil, errInvalidMarketCaps
			}
			s.source = t.String()
			if strings.TrimSpace(s.source) != s.source || len(s.source) == 0 || len(s.source) > 120 || strings.IndexFunc(s.source, func(r rune) bool {
				return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '<' || r == '>'
			}) >= 0 {
				return nil, errInvalidMarketCaps
			}
		case "as_of":
			t, ok := read('"')
			if !ok || !marketCapTimestamp.MatchString(t.String()) {
				return nil, errInvalidMarketCaps
			}
			var err error
			s.at, err = time.Parse(time.RFC3339Nano, t.String())
			if err != nil || s.at.IsZero() || s.at.After(now) {
				return nil, errInvalidMarketCaps
			}
		case "symbols":
			if _, ok := read('{'); !ok {
				return nil, errInvalidMarketCaps
			}
			s.usd = make(map[string]marketCapUSD)
			for d.PeekKind() != '}' {
				if len(s.usd) == maxSymbols {
					return nil, errInvalidMarketCaps
				}
				key, ok := read('"')
				if !ok || !symbolPattern.MatchString(key.String()) {
					return nil, errInvalidMarketCaps
				}
				symbol := key.String()
				value, ok := read('0')
				if !ok {
					return nil, errInvalidMarketCaps
				}
				cap, ok := parseMarketCapUSD(value.String())
				if !ok {
					return nil, errInvalidMarketCaps
				}
				s.usd[symbol] = cap
			}
			if _, ok := read('}'); !ok {
				return nil, errInvalidMarketCaps
			}
		default:
			return nil, errInvalidMarketCaps
		}
	}
	if _, ok := read('}'); !ok || version != 1 || s.source == "" || s.at.IsZero() || len(s.usd) == 0 {
		return nil, errInvalidMarketCaps
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return nil, errInvalidMarketCaps
	}
	return s, nil
}
