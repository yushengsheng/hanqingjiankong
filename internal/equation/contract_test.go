package equation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestDedupChannelScopeStablePagingAndSuccessfulDetailOnlyOnce(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	a := testEvent(103)
	a.Channels = []string{"pricechange", "major"}
	b := testEvent(102)
	b.Channels = []string{"major"}
	mustPage(t, s, page{Items: []wireEvent{a, testEvent(101)}}, false)
	if err = s.commitPage(context.Background(), "major", page{Items: []wireEvent{a, b}}, false, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	first, err := s.Snapshot(context.Background(), "all", "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Items) != 2 || first.Items[0].No != 103 || first.Items[1].No != 102 || !first.HasMore || first.NextCursor == "" {
		t.Fatalf("paging first %+v", first)
	}
	if !reflect.DeepEqual(first.Items[0].Channels, []string{"pricechange", "major"}) {
		t.Fatalf("channel union %+v", first.Items[0])
	}
	last, err := s.Snapshot(context.Background(), "all", first.NextCursor, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(last.Items) != 1 || last.Items[0].No != 101 || last.HasMore {
		t.Fatalf("paging tail %+v", last)
	}
	scoped, err := s.Snapshot(context.Background(), "major", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped.Items) != 2 || !reflect.DeepEqual(scoped.Items[0].Channels, []string{"major"}) || scoped.Items[0].Channel != "major" {
		t.Fatalf("scope mixed %+v", scoped)
	}
	calls := 0
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		calls++
		raw, _ := json.Marshal(a)
		return response(200, string(raw)), nil
	})}
	if err = s.fetchDetail(context.Background(), 103); err != nil {
		t.Fatal(err)
	}
	if err = s.fetchDetail(context.Background(), 103); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("successful detail refetched %d", calls)
	}
	for _, bad := range []string{strings.Repeat("a", 129), base64.RawURLEncoding.EncodeToString([]byte("1:1junk"))} {
		if _, err = s.Snapshot(context.Background(), "all", bad, 20); err == nil {
			t.Fatal("bad cursor accepted")
		}
	}
}
func TestStructuredUnknownsRemainNullAndKnownValuesKeepMeaning(t *testing.T) {
	if got := normalize(map[string]any{"unknown": "opaque"}); got != nil {
		t.Fatalf("unknown structure falsely usable: %+v", got)
	}
	d := normalize(map[string]any{"signal": "us_big_move", "symbol": "AMZN", "rule": "day", "session": "reg", "window": nil, "price": json.Number("255.05"), "ref_price": json.Number("244.37"), "usd_volume": json.Number("4086159988")})
	if d == nil || d.Window != nil || d.Market != "" || d.Exchange != "" || d.Rule != "day" || d.Session != "reg" || d.ReferencePrice == nil || *d.ReferencePrice != 244.37 {
		t.Fatalf("tfmove semantics %+v", d)
	}
	d = normalize(map[string]any{"signal": "price_move", "pct": json.Number("1e999"), "price": -1.0, "window": 0.0, "usd_volume": "5", "reference_price": false})
	raw, _ := json.Marshal(d)
	if strings.Contains(string(raw), `"price"`) || strings.Contains(string(raw), `"window"`) || strings.Contains(string(raw), `"pct"`) || strings.Contains(string(raw), `"usd_volume"`) {
		t.Fatalf("invalid numerics fabricated %s", raw)
	}
}

type rowCapCountingReader struct {
	*strings.Reader
	bytesRead int
}

func (r *rowCapCountingReader) Read(b []byte) (int, error) {
	n, err := r.Reader.Read(b)
	r.bytesRead += n
	return n, err
}

func TestRowCapStopsAllocationBeforeLargeSuffix(t *testing.T) {
	const rowCap = 50
	if pageSize != rowCap {
		t.Fatalf("row cap changed: got %d, want %d", pageSize, rowCap)
	}
	prefix, atCap := `{"items":[`, ""
	for i := 0; i < rowCap+1; i++ {
		if i > 0 {
			prefix += ","
		}
		b, err := json.Marshal(testEvent(int64(1000 - i)))
		if err != nil {
			t.Fatal(err)
		}
		prefix += string(b)
		if i == rowCap-1 {
			atCap = prefix
		}
	}
	if p, err := decodePage([]byte(atCap + `],"next_cursor":"x"}`)); err != nil || len(p.Items) != rowCap || p.NextCursor != "x" {
		t.Fatalf("valid capped page rejected: rows=%d cursor=%q err=%v", len(p.Items), p.NextCursor, err)
	}
	payload := strings.Repeat("x", 500000)
	overflow := testEvent(int64(1000 - rowCap))
	overflow.Data = map[string]any{"suffix": payload}
	largeRow, err := json.Marshal(overflow)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, body string
		boundary   int
	}{
		{"small", prefix + `],"next_cursor":"x"}`, len(prefix)},
		{"large_suffix", prefix + `,{"no":1,"zh":"` + payload + `"}],"next_cursor":"x"}`, len(prefix)},
		{"large_overflow_row", atCap + "," + string(largeRow) + `],"next_cursor":"x"}`, len(atCap)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if len(tc.body) >= maxBody || !json.Valid([]byte(tc.body)) {
				t.Fatal("fixture must be valid JSON below the HTTP body limit")
			}
			// Count real parser reads without imposing a reader/HTTP byte limit.
			// Allow bounded decoder read-ahead, but not buffering/decoding the
			// 500 kB suffix (including when it is inside the first excess row).
			const readAhead = 4 << 10
			r := &rowCapCountingReader{Reader: strings.NewReader(tc.body)}
			p, err := decodePageReader(r)
			if r.bytesRead > tc.boundary+readAhead {
				t.Errorf("parser read suffix after row cap: read=%d boundary=%d read_ahead=%d body=%d", r.bytesRead, tc.boundary, readAhead, len(tc.body))
			}
			if err != errSchema || len(p.Items) != rowCap {
				t.Errorf("parser did not stop before excess row: rows=%d want=%d err=%v", len(p.Items), rowCap, err)
			}
			t.Logf("rows=%d read=%d boundary=%d body=%d err=%v", len(p.Items), r.bytesRead, tc.boundary, len(tc.body), err)
		})
	}
}
func TestFixedHTTPSClientRejectsRedirectsAndProxy(t *testing.T) {
	c := newClient()
	tr := c.Transport.(*http.Transport)
	if tr.Proxy != nil || c.Timeout != 10*time.Second || c.CheckRedirect(&http.Request{}, nil) != http.ErrUseLastResponse {
		t.Fatal("upstream transport boundary missing")
	}
}
