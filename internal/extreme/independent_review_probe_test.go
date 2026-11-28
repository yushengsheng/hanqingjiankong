package extreme

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

// No network, DB, credentials or real notifications: recorder is in-memory.
func TestReviewRejectInvalidCloseAsCurrentShortWindowQuote(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	rec := &mockRecorder{}
	s := NewScanner(DefaultConfig(), rec, nil)
	s.setConnected("spot", true)
	// Preserve an actually received, sampled anchor through the public handler.
	prior := now.Add(-5 * time.Minute)
	data := []byte(strings.ReplaceAll(string(tickerFrame("BTCUSDT", "100", "100", "1", prior.UnixMilli(), prior.Add(-24*time.Hour).Truncate(time.Minute).UnixMilli(), prior.UnixMilli())), `24hrTicker`, `1dTicker`))
	if err := s.handleSpotMessage(data); err != nil {
		t.Fatal(err)
	}
	s.sampleAndEvaluate(context.Background(), prior)
	// Present but invalid negative close timestamp must not become a valid
	// current quote merely because E is current.
	data = []byte(strings.ReplaceAll(string(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-24*time.Hour).Truncate(time.Minute).UnixMilli(), -1)), `24hrTicker`, `1dTicker`))
	if err := s.handleSpotMessage(data); err != nil {
		t.Fatal(err)
	}
	s.sampleAndEvaluate(context.Background(), now)
	st := s.Status()
	if len(rec.events) != 0 || st.SpotCount != 0 {
		t.Fatalf("invalid C=-1 accepted as current quote: fresh_count=%d events=%+v", st.SpotCount, rec.events)
	}
}

func TestReviewStaleRankSnapshotMustNotReviveOnNewUnsampledQuote(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	old := now.Add(-121 * time.Second)
	s := NewScanner(DefaultConfig(), nil, nil)
	s.setConnected("spot", true)
	if err := s.handleSpotMessage(tickerFrame("BTCUSDT", "200", "100", "1", old.UnixMilli(), old.Add(-24*time.Hour).UnixMilli(), old.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	// The source quote is fresh on this sampler pass and expires before the
	// next 5-second pass. Receiving a new quote must not revive the old row.
	s.sampleAndEvaluate(context.Background(), now.Add(-3*time.Second))
	if len(s.Status().Gainers["24h"]) != 0 {
		t.Fatal("fixture old rank was not stale")
	}
	if err := s.handleSpotMessage(tickerFrame("BTCUSDT", "101", "100", "1", now.UnixMilli(), now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	got := s.Status().Gainers["24h"]
	if len(got) != 0 {
		t.Fatalf("fresh coin revived stale snapshot without evaluation: coin_price=%.0f rank=%+v", s.coins["binance:BTCUSDT"].Price, got)
	}
}

func TestReviewDailyWindowRejectsImpossibleDuration(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	rec := &mockRecorder{}
	s := NewScanner(DefaultConfig(), rec, nil)
	s.setConnected("spot", true)
	// A 30-day O/C span is never a valid 1d window, unlike a newly listed
	// pair whose available statistics may reasonably cover less than 24h.
	data := []byte(strings.ReplaceAll(string(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-30*24*time.Hour).UnixMilli(), now.UnixMilli())), `24hrTicker`, `1dTicker`))
	if err := s.handleSpotMessage(data); err != nil {
		t.Fatal(err)
	}
	s.sampleAndEvaluate(context.Background(), now)
	if len(rec.events) != 0 {
		t.Fatalf("30-day source window emitted a 24h event: %+v", rec.events[0])
	}
}

func TestReviewUniverseCardinalityDiagnostic(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	s := NewScanner(DefaultConfig(), nil, nil)
	s.setConnected("spot", true)
	for batch := 0; batch < 2; batch++ {
		for i := 0; i < 256; i++ {
			sym := fmt.Sprintf("REVIEW%dUSDT", batch*256+i)
			if err := s.handleSpotMessage(tickerFrame(sym, "100", "100", "1", now.UnixMilli(), now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli())); err != nil {
				t.Fatal(err)
			}
		}
	}
	totalCap := 0
	for _, c := range s.coins {
		totalCap += cap(c.History)
	}
	t.Logf("distinct symbols=%d preallocated history slots=%d", len(s.coins), totalCap)
}
