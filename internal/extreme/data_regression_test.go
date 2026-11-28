package extreme

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"
)

func tickerFrame(symbol, price, open, volume string, event, start, close int64) []byte {
	return []byte(fmt.Sprintf(`[{"e":"24hrTicker","s":%q,"c":%q,"o":%q,"q":%q,"E":%d,"O":%d,"C":%d}]`, symbol, price, open, volume, event, start, close))
}

func TestRejectInvalidTickerData(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, market := range []string{"spot", "futures"} {
		t.Run(market, func(t *testing.T) {
			for _, bad := range []struct {
				name, symbol, price, open, volume string
				event                             int64
			}{
				{"nan_price", "BTCUSDT", "NaN", "100", "1", now.UnixMilli()},
				{"inf_price", "BTCUSDT", "+Inf", "100", "1", now.UnixMilli()},
				{"nan_open", "BTCUSDT", "200", "NaN", "1", now.UnixMilli()},
				{"nan_volume", "BTCUSDT", "200", "100", "NaN", now.UnixMilli()},
				{"inf_volume", "BTCUSDT", "200", "100", "+Inf", now.UnixMilli()},
				{"bad_volume", "BTCUSDT", "200", "100", "x", now.UnixMilli()},
				{"negative_volume", "BTCUSDT", "200", "100", "-1", now.UnixMilli()},
				{"zero_price", "BTCUSDT", "0", "100", "1", now.UnixMilli()},
				{"missing_time", "BTCUSDT", "200", "100", "1", 0},
				{"future_time", "BTCUSDT", "200", "100", "1", now.Add(time.Hour).UnixMilli()},
				{"invalid_identity", "BTC/USDT", "200", "100", "1", now.UnixMilli()},
			} {
				t.Run(bad.name, func(t *testing.T) {
					rec := &mockRecorder{}
					s := NewScanner(DefaultConfig(), rec, nil)
					s.spotConnected, s.futuresConnected = true, true
					handler := s.handleSpotMessage
					if market == "futures" {
						handler = s.handleFuturesMessage
					}
					if err := handler(tickerFrame(bad.symbol, bad.price, bad.open, bad.volume, bad.event, now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli())); err != nil {
						t.Fatal(err)
					}
					s.sampleAndEvaluate(context.Background(), now)
					if len(s.coins) != 0 || len(rec.events) != 0 {
						t.Errorf("invalid input accepted: coins=%d events=%d", len(s.coins), len(rec.events))
					}
					if _, err := json.Marshal(s.Status()); err != nil {
						t.Errorf("status poisoned: %v", err)
					}
				})
			}
		})
	}
}

func TestOlderOrDuplicateTickerCannotOverwrite(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, futures := range []bool{false, true} {
		s := NewScanner(DefaultConfig(), nil, nil)
		handler := s.handleSpotMessage
		key := "binance:BTCUSDT"
		if futures {
			handler = s.handleFuturesMessage
			key = "binance_futures:BTCUSDT"
		}
		for _, offset := range []time.Duration{0, -time.Second, 0} {
			price := "100"
			if offset != 0 || len(s.coins) > 0 {
				price = "200"
			}
			at := now.Add(offset)
			if err := handler(tickerFrame("BTCUSDT", price, "100", "1", at.UnixMilli(), at.Add(-time.Hour).UnixMilli(), at.UnixMilli())); err != nil {
				t.Fatal(err)
			}
		}
		if s.coins[key].Price != 100 {
			t.Errorf("old/duplicate frame overwrote newest price: %v", s.coins[key].Price)
		}
	}
}

func TestExtremeConfigRejectsNonFiniteAndNegativeCooldown(t *testing.T) {
	for _, v := range []float64{math.NaN(), math.Inf(1), math.Inf(-1)} {
		for i := 0; i < 4; i++ {
			c := DefaultConfig()
			fields := []*float64{&c.Threshold5m, &c.Threshold1h, &c.Threshold4h, &c.Threshold24h}
			*fields[i] = v
			if c.Validate() == nil {
				t.Errorf("field %d accepted %v", i, v)
			}
		}
	}
	c := DefaultConfig()
	c.Cooldown = -time.Second
	if c.Validate() == nil {
		t.Error("negative cooldown silently accepted")
	}
}

func TestSamplerUsesSourceTimeAndPriorAnchors(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	rec := &mockRecorder{}
	s := NewScanner(DefaultConfig(), rec, nil)
	s.spotConnected = true
	quote := now.Add(-30 * time.Second)
	if err := s.handleSpotMessage(tickerFrame("BTCUSDT", "200", "100", "1", quote.UnixMilli(), quote.Add(-time.Hour).UnixMilli(), quote.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	s.sampleAndEvaluate(context.Background(), now)
	coin := s.coins["binance:BTCUSDT"]
	if len(coin.History) != 1 || coin.History[0].Time != quote.Unix() {
		t.Errorf("history relabels source time: %+v", coin.History)
	}
	for i := 1; i <= 5; i++ {
		s.sampleAndEvaluate(context.Background(), now.Add(time.Duration(i)*5*time.Second))
	}
	if len(coin.History) != 1 {
		t.Errorf("one source quote became %d samples", len(coin.History))
	}
	coin.History = []PricePoint{{Time: quote.Unix() - 280, Price: 100}}
	rec.events = nil
	s.sampleAndEvaluate(context.Background(), now)
	if coin.Has5m {
		t.Error("5m accepted an anchor later than quote-time minus window")
	}
	if anchor, ok := findAnchor([]PricePoint{{Time: 700, Price: 1}, {Time: 730, Price: 2}}, 720, 45); !ok || anchor.Time != 700 {
		t.Errorf("must choose prior anchor: %+v %v", anchor, ok)
	}
}

func TestFullTickerUsesActualOpenCloseTimes(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, futures := range []bool{false, true} {
		rec := &mockRecorder{}
		s := NewScanner(DefaultConfig(), rec, nil)
		s.spotConnected, s.futuresConnected = true, true
		if !futures && strings.Contains(s.spotURL, "miniTicker") {
			t.Error("spot still subscribes to timestamp-less miniTicker")
		}
		handler := s.handleSpotMessage
		if futures {
			handler = s.handleFuturesMessage
		}
		start, close := now.Add(-time.Hour), now.Add(-5*time.Second)
		if err := handler(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), start.UnixMilli(), close.UnixMilli())); err != nil {
			t.Fatal(err)
		}
		s.sampleAndEvaluate(context.Background(), now)
		if len(rec.events) != 1 {
			t.Fatalf("expected real rolling ticker event, got %d", len(rec.events))
		}
		e := rec.events[0]
		if !e.AnchorTime.Equal(start) || !e.QuoteTime.Equal(close) {
			t.Errorf("fabricated source times: %+v", e)
		}
		// Missing O must not fabricate an exact baseline time or emit an unauditable event.
		rec = &mockRecorder{}
		s = NewScanner(DefaultConfig(), rec, nil)
		s.spotConnected, s.futuresConnected = true, true
		handler = s.handleSpotMessage
		if futures {
			handler = s.handleFuturesMessage
		}
		if err := handler(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), 0, close.UnixMilli())); err != nil {
			t.Fatal(err)
		}
		s.sampleAndEvaluate(context.Background(), now)
		if len(rec.events) != 0 {
			t.Errorf("missing O fabricated %d event(s)", len(rec.events))
		}
	}
}

func TestExtremeCooldownMustBePositiveAndBounded(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second, 30*24*time.Hour + time.Nanosecond} {
		c := DefaultConfig()
		c.Cooldown = d
		if c.Validate() == nil {
			t.Errorf("invalid cooldown %s accepted", d)
		}
		if c.Cooldown != d {
			t.Errorf("validation mutated %s to %s", d, c.Cooldown)
		}
	}
	c := DefaultConfig()
	c.Cooldown = 30 * 24 * time.Hour
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestHistoryPreservesSourceMillisecondsAndNeverRoundsFutureAnchorBack(t *testing.T) {
	now := time.Now().Truncate(time.Second).Add(500 * time.Millisecond)
	s := NewScanner(DefaultConfig(), nil, nil)
	s.setConnected("spot", true)
	anchor := now.Add(-5*time.Minute + 100*time.Millisecond)
	_ = s.handleSpotMessage(tickerFrame("BTCUSDT", "100", "100", "1", anchor.UnixMilli(), anchor.Add(-time.Hour).UnixMilli(), anchor.UnixMilli()))
	// Historical source data is sampled at its original source time, not fake now.
	s.sampleAndEvaluate(context.Background(), anchor)
	_ = s.handleSpotMessage(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.UnixMilli()))
	s.sampleAndEvaluate(context.Background(), now)
	if s.coins["binance:BTCUSDT"].Has5m {
		t.Error("rounding source timestamp selected anchor 100ms after target")
	}
}

func TestDerivedNonFiniteChangeCannotPoisonStatusOrEvent(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	rec := &mockRecorder{}
	s := NewScanner(DefaultConfig(), rec, nil)
	s.setConnected("spot", true)
	_ = s.handleSpotMessage(tickerFrame("BTCUSDT", "1e300", "1e-300", "1", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.UnixMilli()))
	s.sampleAndEvaluate(context.Background(), now)
	if len(rec.events) > 0 {
		t.Errorf("nonfinite computed change emitted %d events", len(rec.events))
	}
	if _, err := json.Marshal(s.Status()); err != nil {
		t.Errorf("finite input overflow poisoned status: %v", err)
	}
}

func TestInvalidScannerRunReturnsValidationError(t *testing.T) {
	c := DefaultConfig()
	c.Threshold5m = math.NaN()
	s := NewScanner(c, nil, nil)
	// URLs are pinned even though validation must abort before network work.
	s.SetURLs("ws://127.0.0.1:1", "ws://127.0.0.1:1")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := s.Run(ctx); err == nil {
		t.Error("invalid scanner config silently started")
	}
}

func TestOutOfOrderCloseOrInvalidOpenTimeNeverQualifies(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, tc := range []struct {
		name                string
		event, start, close int64
	}{
		{"future_close", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.Add(time.Hour).UnixMilli()},
		{"negative_close", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), -1},
		{"future_open", now.UnixMilli(), now.Add(time.Hour).UnixMilli(), now.UnixMilli()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := &mockRecorder{}
			s := NewScanner(DefaultConfig(), rec, nil)
			s.setConnected("spot", true)
			_ = s.handleSpotMessage(tickerFrame("BTCUSDT", "200", "100", "1", tc.event, tc.start, tc.close))
			s.sampleAndEvaluate(context.Background(), now)
			if len(rec.events) > 0 || len(s.Status().Gainers["24h"]) > 0 {
				t.Error("invalid O/C qualified")
			}
		})
	}
	s, at := alertScanner(t, nil)
	_ = s.handleSpotMessage(tickerFrame("BTCUSDT", "300", "100", "1", at.Add(time.Second).UnixMilli(), at.Add(-time.Hour).UnixMilli(), at.Add(-time.Second).UnixMilli()))
	if s.coins["binance:BTCUSDT"].Price != 200 {
		t.Error("older C overwrote newer source quote")
	}
}
