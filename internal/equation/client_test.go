package equation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestDetailNormalizesLiveSchemaAndDoesNotInventMissingFields(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://api.eqn.news/public/v1/news/100" {
			t.Fatalf("unexpected detail URL %s", r.URL)
		}
		w := testEvent(100)
		w.Data = map[string]any{"signal": "price_major_move", "symbol": "WLFIUSDT", "exchange": "binance", "market": "perp", "pct": -51.53890824622531, "window": 7200, "price": 0.01669, "baseline_price": 0.03444}
		b, _ := json.Marshal(w)
		return response(200, string(b)), nil
	})}
	if err = s.fetchDetail(context.Background(), 100); err != nil {
		t.Fatal(err)
	}
	got, err := s.Snapshot(context.Background(), "all", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	item := got.Items[0]
	if item.DetailState != "ready" || item.Data == nil || item.Data.Market != "perp" || item.Data.ReferencePrice == nil || *item.Data.ReferencePrice != 0.03444 || item.Data.USDVolume != nil || item.Data.Session != "" {
		t.Fatalf("detail normalization/missing contract: %+v data=%+v", item, item.Data)
	}
}
func response(code int, body string) *http.Response {
	return &http.Response{StatusCode: code, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body))}
}
func TestTransientDetailFailurePreservesRawAndRetriesBoundedly(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	s.client = &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) { return nil, errors.New("private upstream text") })}
	for i := 0; i < 3; i++ {
		_ = s.fetchDetail(context.Background(), 100)
	}
	got, err := s.Snapshot(context.Background(), "all", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if got.Items[0].Text != "事件原文" || got.Items[0].Data != nil || got.Items[0].DetailState != "unavailable" {
		t.Fatalf("failed detail hid raw: %+v", got.Items[0])
	}
	var attempts int
	if err = s.db.QueryRow(`SELECT attempts FROM events WHERE no=100`).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if attempts != 3 {
		t.Fatalf("retry not bounded: %d", attempts)
	}
}
