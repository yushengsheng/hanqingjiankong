package extreme

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"marketwatch/internal/model"
)

type mockRecorder struct {
	mu     sync.Mutex
	events []model.Event
}

func (m *mockRecorder) RecordEvent(ctx context.Context, e model.Event) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, e)
	return nil
}

func TestConfigValidation(t *testing.T) {
	c := DefaultConfig()
	if err := c.Validate(); err != nil {
		t.Fatalf("default config invalid: %v", err)
	}

	invalid := c
	invalid.Threshold5m = 0
	if err := invalid.Validate(); err == nil {
		t.Fatal("expected error for threshold5m = 0")
	}

	invalid = c
	invalid.Threshold24h = -5
	if err := invalid.Validate(); err == nil {
		t.Fatal("expected error for negative threshold")
	}
}

func TestScannerIngestionAndEvaluation(t *testing.T) {
	rec := &mockRecorder{}
	cfg := DefaultConfig()
	cfg.Threshold5m = 10.0
	cfg.Threshold24h = 50.0

	scanner := NewScanner(cfg, rec, nil)
	scanner.setConnected("spot", true)
	scanner.setConnected("futures", true)

	now := time.Now()
	nowUnix := now.Unix()
	nowMilli := now.UnixMilli()

	// Simulate Spot ticker
	spotMsg := fmt.Sprintf(`[
		{"e":"24hrTicker","O":%d,"C":%d,"E":%d,"s":"BTCUSDT","c":"60000.00","o":"50000.00","q":"100000000.00"},
		{"e":"24hrTicker","O":%d,"C":%d,"E":%d,"s":"ETHUSDT","c":"2000.00","o":"1000.00","q":"50000000.00"},
		{"e":"24hrTicker","O":%d,"C":%d,"E":%d,"s":"IGNORE","c":"1.00","o":"1.00","q":"100.00"}
	]`, now.Add(-24*time.Hour).UnixMilli(), nowMilli, nowMilli, now.Add(-24*time.Hour).UnixMilli(), nowMilli, nowMilli, now.Add(-24*time.Hour).UnixMilli(), nowMilli, nowMilli)
	if err := scanner.handleSpotMessage([]byte(spotMsg)); err != nil {
		t.Fatalf("handleSpotMessage failed: %v", err)
	}

	// Simulate Futures ticker
	futMsg := fmt.Sprintf(`[
		{"e":"24hrTicker","O":%d,"C":%d,"E":%d,"s":"DOGEUSDT","c":"0.20","o":"0.10","P":"100.00","q":"80000000.00"},
		{"e":"24hrTicker","O":%d,"C":%d,"E":%d,"s":"SOLUSDT","c":"50.00","o":"100.00","P":"-50.00","q":"40000000.00"}
	]`, now.Add(-24*time.Hour).UnixMilli(), nowMilli, nowMilli, now.Add(-24*time.Hour).UnixMilli(), nowMilli, nowMilli)
	if err := scanner.handleFuturesMessage([]byte(futMsg)); err != nil {
		t.Fatalf("handleFuturesMessage failed: %v", err)
	}

	// Verify coins in state
	st := scanner.Status()
	if st.SpotCount != 2 {
		t.Fatalf("expected 2 spot coins, got %d", st.SpotCount)
	}
	if st.FuturesCount != 2 {
		t.Fatalf("expected 2 futures coins, got %d", st.FuturesCount)
	}

	// Set up price history on BTCUSDT to test 5m alert
	scanner.mu.Lock()
	btc := scanner.coins["binance:BTCUSDT"]
	// 5m ago price was 50000 (now 60000 -> +20% move, > 10% threshold)
	btc.History = []PricePoint{
		{Time: nowUnix - 300, Price: 50000.0},
	}
	scanner.mu.Unlock()

	// Run sampleAndEvaluate
	scanner.sampleAndEvaluate(context.Background(), now)

	// Check recorded events
	rec.mu.Lock()
	events := append([]model.Event(nil), rec.events...)
	rec.mu.Unlock()

	if len(events) == 0 {
		t.Fatal("expected extreme alert events, got 0")
	}

	found5m := false
	found24h := false
	for _, e := range events {
		if e.Symbol == "BTCUSDT" && e.Window == "5m0s" {
			found5m = true
			if e.Direction != "up" || e.Change < 19.9 {
				t.Fatalf("unexpected 5m event: %+v", e)
			}
		}
		if e.Symbol == "ETHUSDT" && e.Window == "24h0m0s" {
			found24h = true
			if e.Direction != "up" || e.Change < 99.0 {
				t.Fatalf("unexpected 24h event: %+v", e)
			}
		}
	}
	if !found5m {
		t.Fatal("expected 5m alert for BTCUSDT")
	}
	if !found24h {
		t.Fatal("expected 24h alert for ETHUSDT")
	}

	// Check rankings
	st = scanner.Status()
	gainers24h := st.Gainers["24h"]
	if len(gainers24h) == 0 {
		t.Fatal("expected 24h gainers")
	}
	// ETHUSDT (+100%) and DOGEUSDT (+100%) should be at the top
	if gainers24h[0].Symbol != "ETHUSDT" && gainers24h[0].Symbol != "DOGEUSDT" {
		t.Fatalf("expected ETHUSDT or DOGEUSDT top gainer, got %s", gainers24h[0].Symbol)
	}

	losers24h := st.Losers["24h"]
	if len(losers24h) == 0 || losers24h[0].Symbol != "SOLUSDT" {
		t.Fatalf("expected SOLUSDT top loser, got %+v", losers24h)
	}

	// Verify cooldown stops repeated alerts for the SAME condition within 4 hours
	// Even if price keeps rising (e.g. from 20% to 25%), it must NOT trigger again
	rec.mu.Lock()
	rec.events = nil
	rec.mu.Unlock()

	scanner.mu.Lock()
	btc.Price = 62500.0 // +25% move over 50000 anchor, higher than previous 20%
	scanner.mu.Unlock()

	scanner.sampleAndEvaluate(context.Background(), now.Add(10*time.Second))
	rec.mu.Lock()
	newCount := len(rec.events)
	rec.mu.Unlock()
	if newCount != 0 {
		t.Fatalf("expected 0 events for same condition when price increases within cooldown, got %d", newCount)
	}

	// Verify cross-market cooldown: BTCUSDT on futures for 5m is also suppressed by BTCUSDT spot cooldown
	scanner.mu.Lock()
	scanner.coins["binance_futures:BTCUSDT"] = &CoinData{
		Symbol:      "BTCUSDT",
		Market:      "binance_futures",
		Price:       62500.0,
		QuoteTime:   now.Add(15 * time.Second),
		LastReceive: now, Eligible: true,
		History: []PricePoint{
			{Time: nowUnix - 300, Price: 50000.0},
			{Time: nowUnix, Price: 62500.0},
		},
	}
	scanner.mu.Unlock()

	scanner.sampleAndEvaluate(context.Background(), now.Add(15*time.Second))
	rec.mu.Lock()
	futuresCount := len(rec.events)
	rec.mu.Unlock()
	if futuresCount != 0 {
		t.Fatalf("expected 0 events for cross-market same symbol cooldown, got %d", futuresCount)
	}

	// But a DIFFERENT condition on the same coin (e.g. 1h >= 20%) CAN trigger
	scanner.mu.Lock()
	btc.History = []PricePoint{
		{Time: nowUnix - 3600, Price: 40000.0},
		{Time: nowUnix - 300, Price: 50000.0},
		{Time: nowUnix, Price: 60000.0},
	}
	scanner.mu.Unlock()

	scanner.sampleAndEvaluate(context.Background(), now.Add(20*time.Second))
	rec.mu.Lock()
	diffEvents := append([]model.Event(nil), rec.events...)
	rec.events = nil
	rec.mu.Unlock()

	found1h := false
	for _, e := range diffEvents {
		if e.Symbol == "BTCUSDT" && e.Window == "1h0m0s" {
			found1h = true
		}
	}
	if !found1h {
		t.Fatal("expected 1h alert for BTCUSDT even though 5m is in cooldown")
	}

	// After 4 hours with fresh quote time, the 5m condition can alert again
	later := now.Add(5 * time.Hour)
	scanner.mu.Lock()
	for _, c := range scanner.coins {
		c.QuoteTime = later
		c.LastReceive = later
		c.OpenTime, c.CloseTime = later.Add(-24*time.Hour), later
		if c.Symbol == "BTCUSDT" {
			c.History = []PricePoint{{Time: later.Unix() - 300, Price: 50000}}
		}
	}
	scanner.mu.Unlock()

	scanner.sampleAndEvaluate(context.Background(), later)
	rec.mu.Lock()
	afterCooldown := len(rec.events)
	rec.mu.Unlock()
	found5mAfterCooldown := false
	for _, e := range rec.events {
		if e.Symbol == "BTCUSDT" && e.Window == "5m0s" {
			found5mAfterCooldown = true
		}
	}
	if !found5mAfterCooldown {
		t.Error("expected specifically BTCUSDT 5m after cooldown")
	}
	if afterCooldown == 0 {
		t.Fatal("expected alert again after 4-hour cooldown passed")
	}
}
