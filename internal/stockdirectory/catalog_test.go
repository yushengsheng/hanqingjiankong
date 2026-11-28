package stockdirectory

import (
	"fmt"
	"io"
	"strings"
	"testing"
)

func TestParseExactSizeLimitAndTrailingData(t *testing.T) {
	const document = `{"symbols":[{"symbol":"AAPL"}],"totalElements":1}`
	for _, tc := range []struct {
		name string
		pad  int
		tail string
		ok   bool
	}{
		{"exact limit", MaxBytes - len(document), "", true},
		{"one extra byte", MaxBytes - len(document), " ", false},
		{"second document", 4, `[]`, false},
		{"invalid trailer", 4, `"`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pad := spaces(tc.pad)
			r := io.MultiReader(strings.NewReader(document), &pad, strings.NewReader(tc.tail))
			rows, err := Parse(r)
			if tc.ok {
				if err != nil || len(rows) != 1 || rows[0].Symbol != "AAPL" {
					t.Fatalf("directory at the exact byte limit failed: %v", err)
				}
			} else if rows != nil || err != ErrInvalid {
				t.Fatal("invalid input did not fail with the sanitized error")
			}
		})
	}
}

type spaces int

type finalDirectoryRead struct {
	err  error
	sent bool
}

func (r *finalDirectoryRead) Read(p []byte) (int, error) {
	if r.sent {
		return 0, io.EOF
	}
	r.sent = true
	return copy(p, `{"symbols":[{"symbol":"AAPL"}]}`), r.err
}

func TestParseRejectsCompleteJSONFromFailedReader(t *testing.T) {
	if rows, err := Parse(&finalDirectoryRead{err: io.ErrUnexpectedEOF}); rows != nil || err != ErrInvalid {
		t.Fatalf("accepted complete JSON from failed reader: rows=%+v err=%v", rows, err)
	}
	if rows, err := Parse(&finalDirectoryRead{err: io.EOF}); err != nil || len(rows) != 1 {
		t.Fatalf("rejected valid final read: rows=%+v err=%v", rows, err)
	}
}

func (s *spaces) Read(p []byte) (int, error) {
	if *s == 0 {
		return 0, io.EOF
	}
	n := min(len(p), int(*s))
	for i := range p[:n] {
		p[i] = ' '
	}
	*s -= spaces(n)
	return n, nil
}

func TestParseExactRecordLimit(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"symbols":[`)
	for i := 0; i < MaxSymbols; i++ {
		if i != 0 {
			b.WriteByte(',')
		}
		fmt.Fprintf(&b, `{"symbol":"S%05d"}`, MaxSymbols-i)
	}
	fmt.Fprintf(&b, `],"total":%d}`, MaxSymbols)
	rows, err := Parse(strings.NewReader(b.String()))
	if err != nil || len(rows) != MaxSymbols || rows[0].Symbol != "S00001" {
		t.Fatalf("directory at exact record limit did not sort and validate: %v", err)
	}
	// The extra opening brace is enough to reject the (MaxSymbols+1)th
	// record without reading its contents or the rest of the response.
	tooMany := strings.Replace(b.String(), `],"total":`, `,{`, 1)
	tooMany = tooMany[:strings.LastIndexByte(tooMany, '{')+1]
	r := &mustNotRead{t: t}
	if rows, err := Parse(io.MultiReader(strings.NewReader(tooMany), r)); rows != nil || err != ErrInvalid {
		t.Fatal("surplus record did not fail with the sanitized error")
	}
}

type mustNotRead struct{ t *testing.T }

func (r *mustNotRead) Read([]byte) (int, error) {
	r.t.Helper()
	r.t.Fatal("parsed past the record limit")
	return 0, io.EOF
}
