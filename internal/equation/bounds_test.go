package equation

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestETag304CannotMaskNewerHeadDuringRepair(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(110)}, NextCursor: "gap"}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(120)}, NextCursor: "new-gap"}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(105), testEvent(100)}}, true)
	var etag string
	if err = s.db.QueryRow(`SELECT etag FROM channels WHERE key='pricechange'`).Scan(&etag); err != nil {
		t.Fatal(err)
	}
	if etag != "" {
		t.Fatalf("completed repair retains latest ETag %q, masking unbridged 110..120", etag)
	}
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("If-None-Match") != "" {
			t.Fatal("unbridged latest conditionally skipped")
		}
		b, _ := json.Marshal(page{Items: []wireEvent{testEvent(120), testEvent(119)}, NextCursor: "new-gap"})
		return response(200, string(b)), nil
	})}
	if err = s.fetchPage(context.Background(), "pricechange", false); err != nil {
		t.Fatal(err)
	}
	cp, target, cursor := checkpoint(t, s)
	if cp != 110 || target != 120 || cursor != "new-gap" {
		t.Fatalf("newer bridge missing: %d %d %s", cp, target, cursor)
	}
}
func TestRetentionCannotRewindCheckpointOrResurrectRetainedDedup(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	if _, err = s.db.Exec(`UPDATE events SET received=1`); err != nil {
		t.Fatal(err)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(101), testEvent(100)}}, false)
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM events WHERE no=100`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("30-day received retention not enforced")
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	if err = s.db.QueryRow(`SELECT count(*) FROM events WHERE no=100`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("retained event resurrected")
	}
	cp, _, _ := checkpoint(t, s)
	if cp != 101 {
		t.Fatalf("retention rewound checkpoint %d", cp)
	}
}
func TestSchemaErrorDoesNotAdvanceCheckpointAndBoundsRecords(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		return response(200, `{"items":[{"no":101,"time":"invalid"}],"next_cursor":"bad"}`), nil
	})}
	if err = s.fetchPage(context.Background(), "pricechange", false); err == nil {
		t.Fatal("invalid time accepted")
	}
	cp, _, _ := checkpoint(t, s)
	if cp != 100 {
		t.Fatal("schema failure advanced checkpoint")
	}
	got, err := s.Snapshot(context.Background(), "all", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if got.Items[0].No != 100 || got.Status.Channels[0].Error == "" {
		t.Fatal("schema failure destroyed old evidence/status")
	}
	// The parser must stop at the row cap before malformed/large trailing records.
	var b strings.Builder
	b.WriteString(`{"items":[`)
	for i := 0; i < 51; i++ {
		if i > 0 {
			b.WriteByte(',')
		}
		raw, _ := json.Marshal(testEvent(int64(1000 - i)))
		b.Write(raw)
	}
	b.WriteString(`,INVALID],"next_cursor":"x"}`)
	if _, err = decodePage([]byte(b.String())); err == nil {
		t.Fatal("unbounded rows accepted")
	}
	for _, body := range []string{`{"items":null}`, `{"items":[],"items":[]}`, `{"items":[],"next_cursor":"again"}`} {
		if _, err = decodePage([]byte(body)); err == nil {
			t.Fatalf("malformed schema accepted %s", body)
		}
	}
}
func TestExhaustedRepairLeavesExplicitGapAndCheckpointUnchanged(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(110)}, NextCursor: "gap"}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(108)}}, true)
	cp, _, _ := checkpoint(t, s)
	if cp != 100 {
		t.Fatalf("upstream exhaustion before checkpoint falsely completed: %d", cp)
	}
	got, err := s.Snapshot(context.Background(), "all", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Status.Channels[0].GapPending || got.Status.Channels[0].Error == "" {
		t.Fatalf("unrecoverable gap not explicit: %+v", got.Status)
	}
}

func TestHTTPBoundsBodyAndRejectsCompleteBodyWithTransportError(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	clock := time.Now()
	s.now = func() time.Time { return clock }
	s.wait = func(_ context.Context, d time.Duration) error { clock = clock.Add(d); return nil }
	for _, reader := range []io.ReadCloser{io.NopCloser(strings.NewReader(strings.Repeat(" ", maxBody+1))), io.NopCloser(&brokenReader{})} {
		s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			resp := response(200, "")
			resp.Body = reader
			return resp, nil
		})}
		if _, _, _, err = s.request(context.Background(), "/news", ""); err == nil {
			t.Fatal("oversize or transport-truncated response accepted")
		}
	}
}

type brokenReader struct{ done bool }

func (r *brokenReader) Read(p []byte) (int, error) {
	if r.done {
		return 0, io.EOF
	}
	r.done = true
	return copy(p, `{"items":[]}`), fmt.Errorf("read failed")
}
