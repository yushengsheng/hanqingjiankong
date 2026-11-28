package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/provider"
	"marketwatch/internal/store"
	"marketwatch/internal/webhook"
)

// Local synthetic prices exercise real HTTP adapters + SQLite + outgoing HTTP.
// This is deliberately NOT evidence of live prices or a completed phone call.
func TestHTTPToSQLiteToWebhookEndToEnd(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Minute).Add(10 * time.Second)
	var mu sync.Mutex
	received := []model.Event{}
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var e model.Event
		if err := json.NewDecoder(r.Body).Decode(&e); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		if r.Header.Get("Idempotency-Key") != e.ID {
			t.Error("missing idempotency header")
		}
		mu.Lock()
		received = append(received, e)
		mu.Unlock()
		w.WriteHeader(204)
	}))
	defer receiver.Close()
	feedServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v3/aggTrades":
			json.NewEncoder(w).Encode([]map[string]any{{"a": 1, "p": "110", "T": now.UnixMilli()}})
		case "/api/v3/klines":
			target := now.Add(-time.Hour)
			open := target.Truncate(time.Minute).Add(-time.Minute)
			json.NewEncoder(w).Encode([][]any{{open.UnixMilli(), "100", "100", "100", "100", "1", open.Add(time.Minute).Add(-time.Millisecond).UnixMilli(), "100", 1, "0", "0", "0"}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer feedServer.Close()
	path := filepath.Join(t.TempDir(), "e2e.db")
	db, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	sender, err := webhook.New(receiver.URL, nil, time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	rule := model.Rule{ID: "local-e2e", Market: "binance", Symbol: "BTCUSDT", Window: time.Hour, Threshold: 5, Direction: "both", Cooldown: time.Hour, ResetRatio: .8, AnchorTolerance: 2 * time.Minute, MaxPriceAge: time.Minute}
	options := Options{Store: db, Rules: []model.Rule{rule}, Feeds: map[string]Feed{"binance": provider.NewBinance(feedServer.URL, &http.Client{Timeout: time.Second})}, Sender: sender, TTL: 5 * time.Minute, HistoryRetention: 32 * 24 * time.Hour, RequestTimeout: time.Second, MaxAttempts: 1, RetryInterval: time.Second}
	m, err := New(options)
	if err != nil {
		t.Fatal(err)
	}
	results := m.Tick(context.Background(), now)
	if len(results) != 1 || results[0].Status != "triggered" {
		t.Fatalf("no end-to-end trigger %+v", results)
	}
	if err = m.Deliver(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	db.Close()
	db, err = store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	options.Store = db
	m, err = New(options)
	if err != nil {
		t.Fatal(err)
	}
	m.Tick(context.Background(), now.Add(time.Second))
	if err = m.Deliver(context.Background(), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(received) != 1 || received[0].RuleID != rule.ID || received[0].Change < 9.9 {
		t.Fatalf("receiver %+v", received)
	}
}
