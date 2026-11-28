package extreme

import (
	"context"
	"testing"
	"time"
)

func TestDisconnectedAndStaleQuotesAreIneligible(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	rec := &mockRecorder{}
	s := NewScanner(DefaultConfig(), rec, nil)
	if err := s.handleSpotMessage(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	s.sampleAndEvaluate(context.Background(), now)
	if len(rec.events) != 0 || len(s.Status().Gainers["24h"]) != 0 {
		t.Error("disconnected ticker qualified for alerts/rankings")
	}
	s.setConnected("spot", true)
	s.sampleAndEvaluate(context.Background(), now)
	if len(rec.events) != 0 || len(s.Status().Gainers["24h"]) != 0 {
		t.Error("reconnect restored cached quote without new valid frame")
	}
	fresh := now.Add(time.Second)
	if err := s.handleSpotMessage(tickerFrame("BTCUSDT", "200", "100", "1", fresh.UnixMilli(), fresh.Add(-time.Hour).UnixMilli(), fresh.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	s.sampleAndEvaluate(context.Background(), fresh)
	if len(rec.events) != 1 || len(s.Status().Gainers["24h"]) != 1 {
		t.Fatal("new post-reconnect frame not eligible")
	}
	before := s.Status().LastUpdated
	s.sampleAndEvaluate(context.Background(), fresh.Add(121*time.Second))
	if len(s.Status().Gainers["24h"]) != 0 {
		t.Error("stale quote stayed ranked")
	}
	if s.Status().LastUpdated != before {
		t.Error("sampler advanced last_updated without market data")
	}
	s.setConnected("spot", false)
	if len(s.Status().Gainers["24h"]) != 0 {
		t.Error("disconnect retained rank before next evaluation")
	}
}

func TestDisconnectImmediatelyInvalidatesExistingRanks(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	s := NewScanner(DefaultConfig(), nil, nil)
	s.setConnected("spot", true)
	_ = s.handleSpotMessage(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.UnixMilli()))
	s.sampleAndEvaluate(context.Background(), now)
	if len(s.Status().Gainers["24h"]) != 1 {
		t.Fatal("fixture has no initial rank")
	}
	s.setConnected("spot", false)
	if s.Status().SpotCount != 0 || len(s.Status().Gainers["24h"]) != 0 {
		t.Error("disconnect must invalidate status synchronously")
	}
}

func TestMuteKeepsRankingAndHistoryButDoesNotReserveCooldown(t *testing.T) {
	rec := &mockRecorder{}
	s, now := alertScanner(t, rec)
	c := s.GetConfig()
	c.NotifyWechat = false
	s.UpdateConfig(c)
	s.sampleAndEvaluate(context.Background(), now)
	if len(rec.events) != 0 || len(s.lastAlerts) != 0 || len(s.reservations) != 0 {
		t.Error("muted scanner created/reserved an alert")
	}
	if len(s.Status().Gainers["24h"]) != 1 || len(s.coins["binance:BTCUSDT"].History) != 1 {
		t.Error("mute stopped observation")
	}
	c.NotifyWechat = true
	s.UpdateConfig(c)
	s.sampleAndEvaluate(context.Background(), now.Add(time.Second))
	if len(rec.events) != 1 {
		t.Error("muted evaluation consumed cooldown")
	}
}

func TestReconnectDoesNotReviveOldRankBeforeRecalculation(t *testing.T) {
	s, now := alertScanner(t, nil)
	s.sampleAndEvaluate(context.Background(), now)
	s.setConnected("spot", false)
	s.setConnected("spot", true)
	later := now.Add(time.Second)
	_ = s.handleSpotMessage(tickerFrame("BTCUSDT", "300", "100", "1", later.UnixMilli(), later.Add(-time.Hour).UnixMilli(), later.UnixMilli()))
	if len(s.Status().Gainers["24h"]) > 0 {
		t.Error("post-reconnect quote revived prior-generation ranking snapshot")
	}
	s.sampleAndEvaluate(context.Background(), later)
	if got := s.Status().Gainers["24h"]; len(got) != 1 || got[0].Price != 300 {
		t.Errorf("new ranking did not recover: %+v", got)
	}
}

func TestEmptyStatusRetainsAllWindowKeys(t *testing.T) {
	s := NewScanner(DefaultConfig(), nil, nil)
	st := s.Status()
	for _, w := range []string{"5m", "1h", "4h", "24h"} {
		if _, ok := st.Gainers[w]; !ok {
			t.Errorf("gainers missing %s", w)
		}
		if _, ok := st.Losers[w]; !ok {
			t.Errorf("losers missing %s", w)
		}
	}
}
