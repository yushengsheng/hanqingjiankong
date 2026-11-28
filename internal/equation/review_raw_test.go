package equation

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const reviewRawDetail = `{"no":100,"time":"1970-01-01T00:01:40Z","zh":"事件原文","data":{"symbol":"BTCUSDT","unknown_nested":{"precision":12345678901234567890}},"future_top":{"opaque":[1,2,3]}}`

func reviewRawTransport(s *Service) {
	s.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) { return response(200, reviewRawDetail), nil })}
	s.wait = func(ctx context.Context, _ time.Duration) error { return ctx.Err() }
}
func TestReviewRawDetailPreservedPrivatelyAndCascades(t *testing.T) {
	path := filepath.Join(t.TempDir(), "raw.db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	reviewRawTransport(s)
	if err = s.fetchDetail(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var raw []byte
	if err = s.db.QueryRow(`SELECT payload FROM raw_details WHERE no=100`).Scan(&raw); err != nil {
		t.Fatalf("full raw detail missing: %v", err)
	}
	if !bytes.Equal(raw, []byte(reviewRawDetail)) {
		t.Fatalf("unknown fields or raw precision lost: %s", raw)
	}
	snap := reviewSnapshot(t, s)
	if len(snap.Items) != 1 || snap.Items[0].DetailState != "ready" || snap.Items[0].Data == nil || snap.Items[0].Data.Symbol != "BTCUSDT" {
		t.Fatalf("normalized read broken: %+v", snap.Items)
	}
	b, _ := json.Marshal(snap)
	if strings.Contains(string(b), "unknown_nested") || strings.Contains(string(b), "future_top") || snap.NotificationsEnabled {
		t.Fatal("private raw leaked to normalized/display-only API")
	}
	if _, err = s.db.Exec(`UPDATE events SET received=1`); err != nil {
		t.Fatal(err)
	}
	mustPage(t, s, page{}, false)
	var count int
	if err = s.db.QueryRow(`SELECT count(*) FROM raw_details`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatal("raw detail outlived retained body")
	}
}
func TestReviewRawDetailAndReadyStateCommitAtomically(t *testing.T) {
	s := reviewService(t)
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	reviewRawTransport(s)
	if _, err := s.db.Exec(`CREATE TRIGGER reject_ready BEFORE UPDATE ON events WHEN NEW.detail_state='ready' BEGIN SELECT RAISE(ABORT,'inject detail commit failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := s.fetchDetail(context.Background(), 100); err == nil {
		t.Fatal("detail write failure not injected")
	}
	var count, attempts int
	var state string
	if err := s.db.QueryRow(`SELECT count(*) FROM raw_details`).Scan(&count); err != nil {
		t.Fatalf("private bounded raw store missing: %v", err)
	}
	if err := s.db.QueryRow(`SELECT detail_state,attempts FROM events WHERE no=100`).Scan(&state, &attempts); err != nil {
		t.Fatal(err)
	}
	if count != 0 || state != "pending" || attempts != 0 {
		t.Fatalf("partial detail commit raw=%d state=%s attempts=%d", count, state, attempts)
	}
	if _, err := s.db.Exec(`DROP TRIGGER reject_ready`); err != nil {
		t.Fatal(err)
	}
	if err := s.fetchDetail(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(`SELECT count(*) FROM raw_details WHERE length(payload)<=1048576`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("raw retry not committed: count=%d err=%v", count, err)
	}
}
