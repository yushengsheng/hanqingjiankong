package extreme

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCoinUniverseHasSharedHardLimitAndRetainsExistingUpdates(t *testing.T) {
	const limit = 4096 // total market+symbol identities, not a per-stream allowance
	now := time.Now().Truncate(time.Millisecond)
	s := NewScanner(DefaultConfig(), nil, nil)
	for i := 0; i < limit+128; i++ {
		handler := s.handleSpotMessage
		if i%2 == 1 {
			handler = s.handleFuturesMessage
		}
		symbol := fmt.Sprintf("BOUND%dUSDT", i)
		if err := handler(tickerFrame(symbol, "100", "100", "1", now.UnixMilli(), now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli())); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.coins) != limit {
		t.Errorf("coin universe grew beyond the shared hard bound: got=%d want=%d", len(s.coins), limit)
	}
	later := now.Add(time.Second)
	if err := s.handleSpotMessage(tickerFrame("BOUND0USDT", "101", "100", "1", later.UnixMilli(), later.Add(-24*time.Hour).UnixMilli(), later.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	coin := s.coins["binance:BOUND0USDT"]
	if coin.Price != 101 || !coin.QuoteTime.Equal(later) {
		t.Fatal("full universe blocked updates to an existing coin")
	}
	for _, c := range s.coins {
		if cap(c.History) != 0 {
			t.Fatal("unsampled identities allocated history")
		}
	}
	// Normal inactive collection opens capacity again without evicting active
	// identities or unbounding the map. These quotes are disconnected, so no
	// history allocations are needed while testing retention.
	coin.QuoteTime, coin.LastReceive = now.Add(-25*time.Hour), now.Add(-25*time.Hour)
	s.sampleAndEvaluate(context.Background(), now)
	if len(s.coins) != limit-1 {
		t.Errorf("inactive identity did not release exactly one slot: %d", len(s.coins))
	}
	if err := s.handleFuturesMessage(tickerFrame("REPLACEMENTUSDT", "100", "100", "1", later.UnixMilli(), later.Add(-24*time.Hour).UnixMilli(), later.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	if len(s.coins) != limit || s.coins["binance_futures:REPLACEMENTUSDT"] == nil {
		t.Errorf("collected universe slot was not reusable: count=%d", len(s.coins))
	}
}

func TestHistoryAllocationWaitsForFirstEligibleSample(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	s := NewScanner(DefaultConfig(), nil, nil)
	if err := s.handleSpotMessage(tickerFrame("BTCUSDT", "100", "100", "1", now.UnixMilli(), now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	coin := s.coins["binance:BTCUSDT"]
	if cap(coin.History) != 0 {
		t.Errorf("ingestion allocated %d history slots before any sample", cap(coin.History))
	}
	s.sampleAndEvaluate(context.Background(), now)
	if cap(coin.History) != 0 {
		t.Errorf("disconnected quote allocated %d history slots", cap(coin.History))
	}
	s.setConnected("spot", true)
	later := now.Add(time.Second)
	if err := s.handleSpotMessage(tickerFrame("BTCUSDT", "100", "100", "1", later.UnixMilli(), later.Add(-24*time.Hour).UnixMilli(), later.UnixMilli())); err != nil {
		t.Fatal(err)
	}
	if cap(coin.History) != 0 {
		t.Error("fresh ingestion allocated history ahead of the sampler")
	}
	s.sampleAndEvaluate(context.Background(), later)
	if len(coin.History) != 1 || cap(coin.History) > maxHistoryPoints || coin.History[0].Millis != later.UnixMilli() {
		t.Fatalf("eligible sample did not initialize bounded source history: %+v", coin.History)
	}
}

func TestDailyStatisticsSpanUsesFeedSpecificUpperBound(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, market := range []string{"spot", "futures"} {
		limit := 24 * time.Hour
		if market == "spot" {
			limit += time.Minute
		}
		for _, span := range []time.Duration{time.Hour, 24*time.Hour - time.Millisecond, 24 * time.Hour, 24*time.Hour + time.Millisecond, 24*time.Hour + time.Minute - time.Millisecond, 24*time.Hour + time.Minute, 24*time.Hour + time.Minute + time.Millisecond, 30 * 24 * time.Hour} {
			t.Run(market+"/"+span.String(), func(t *testing.T) {
				rec := &mockRecorder{}
				s := NewScanner(DefaultConfig(), rec, nil)
				s.setConnected(market, true)
				handler, event := s.handleSpotMessage, "1dTicker"
				if market == "futures" {
					handler, event = s.handleFuturesMessage, "24hrTicker"
				}
				start := now.Add(-span)
				frame := []byte(strings.ReplaceAll(string(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), start.UnixMilli(), now.UnixMilli())), "24hrTicker", event))
				if err := handler(frame); err != nil {
					t.Fatal(err)
				}
				s.sampleAndEvaluate(context.Background(), now)
				st := s.Status()
				if st.SpotCount+st.FuturesCount != 1 {
					t.Fatal("statistics span must not remove an otherwise valid source close quote")
				}
				if span > limit {
					if len(rec.events) != 0 || len(st.Gainers["24h"])+len(st.Losers["24h"]) != 0 {
						t.Fatalf("%s accepted impossible statistics span %s: %+v", market, span, rec.events)
					}
					return
				}
				if len(rec.events) != 1 || len(st.Gainers["24h"]) != 1 || len(st.Losers["24h"]) != 1 {
					t.Fatalf("valid actual statistics not evaluated: %+v", rec.events)
				}
				e := rec.events[0]
				if e.Window != "24h0m0s" || !e.AnchorTime.Equal(start) || !e.QuoteTime.Equal(now) || e.Change != 100 || e.AnchorPrice != 100 {
					t.Fatalf("statistics source times/values fabricated: %+v", e)
				}
				if !strings.Contains(st.Window24hSource, "actual O/C") || !strings.Contains(st.Window24hSource, "not a local exact window") {
					t.Fatalf("statistics falsely labelled exact 24h: %q", st.Window24hSource)
				}
			})
		}
	}
}

func TestRankSnapshotFreshnessIsIndependentOfMutableCoin(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, market := range []string{"spot", "futures"} {
		t.Run(market, func(t *testing.T) {
			s := NewScanner(DefaultConfig(), nil, nil)
			s.setConnected(market, true)
			handler := s.handleSpotMessage
			if market == "futures" {
				handler = s.handleFuturesMessage
			}
			old := now.Add(-121 * time.Second)
			if err := handler(tickerFrame("BTCUSDT", "200", "100", "1", old.UnixMilli(), old.Add(-24*time.Hour).UnixMilli(), old.UnixMilli())); err != nil {
				t.Fatal(err)
			}
			s.sampleAndEvaluate(context.Background(), now.Add(-3*time.Second))
			if len(s.gainers["24h"]) != 1 || len(s.Status().Gainers["24h"]) != 0 {
				t.Fatal("fixture must contain a snapshot that has since expired")
			}
			if err := handler(tickerFrame("BTCUSDT", "101", "100", "1", now.UnixMilli(), now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli())); err != nil {
				t.Fatal(err)
			}
			st := s.Status()
			if st.SpotCount+st.FuturesCount != 1 || len(st.Gainers["24h"])+len(st.Losers["24h"]) != 0 {
				t.Fatalf("fresh mutable coin revived expired ranking: %+v / %+v", st.Gainers["24h"], st.Losers["24h"])
			}
			s.sampleAndEvaluate(context.Background(), now)
			st = s.Status()
			if got := st.Gainers["24h"]; len(got) != 1 || got[0].Price != 101 || got[0].Change != 1 {
				t.Fatalf("fresh evaluation did not recover correct ranking: %+v", got)
			}
			for _, invalid := range []string{"", "not-a-time", formatTime(now.Add(time.Hour))} {
				s.gainers["24h"][0].QuoteTime, s.losers["24h"][0].QuoteTime = invalid, invalid
				st = s.Status()
				if len(st.Gainers["24h"])+len(st.Losers["24h"]) != 0 {
					t.Errorf("invalid snapshot source time %q accepted", invalid)
				}
			}
		})
	}
}

func TestInvalidCloseCannotSupplyAnyCurrentQuote(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	for _, market := range []string{"spot", "futures"} {
		for _, close := range []int64{-1, 0} {
			for _, omitted := range []bool{false, true} {
				if omitted && close != 0 {
					continue
				}
				t.Run(fmt.Sprintf("%s/C=%d/omitted=%v", market, close, omitted), func(t *testing.T) {
					rec := &mockRecorder{}
					s := NewScanner(DefaultConfig(), rec, nil)
					s.setConnected(market, true)
					handler, key := s.handleSpotMessage, "binance:BTCUSDT"
					if market == "futures" {
						handler, key = s.handleFuturesMessage, "binance_futures:BTCUSDT"
					}
					prior := now.Add(-5 * time.Minute)
					if err := handler(tickerFrame("BTCUSDT", "100", "100", "1", prior.UnixMilli(), prior.Add(-24*time.Hour).UnixMilli(), prior.UnixMilli())); err != nil {
						t.Fatal(err)
					}
					s.sampleAndEvaluate(context.Background(), prior)
					if len(s.coins[key].History) != 1 {
						t.Fatal("fixture did not retain a sampled source anchor")
					}
					frame := tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-24*time.Hour).UnixMilli(), close)
					if omitted {
						frame = []byte(strings.ReplaceAll(string(frame), `,"C":0`, ""))
					}
					if err := handler(frame); err != nil {
						t.Fatal(err)
					}
					s.sampleAndEvaluate(context.Background(), now)
					st := s.Status()
					if st.SpotCount+st.FuturesCount != 0 || len(rec.events) != 0 {
						t.Fatalf("invalid close supplied a current quote: counts=%d/%d events=%+v", st.SpotCount, st.FuturesCount, rec.events)
					}
					coin := s.coins[key]
					if coin.Price != 100 || !coin.QuoteTime.Equal(prior) || len(coin.History) != 1 {
						t.Fatalf("invalid close mutated the previous source/history: %+v", coin)
					}
					// Rejected data does not poison ordering: the same E with a valid
					// C must still produce the real five-minute event.
					if err := handler(tickerFrame("BTCUSDT", "200", "100", "1", now.UnixMilli(), now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli())); err != nil {
						t.Fatal(err)
					}
					s.sampleAndEvaluate(context.Background(), now)
					found := false
					for _, e := range rec.events {
						found = found || e.Window == "5m0s" && e.AnchorTime.Equal(prior) && e.QuoteTime.Equal(now)
					}
					if !found {
						t.Fatal("a valid full ticker did not recover the actual five-minute alert")
					}
				})
			}
		}
	}
}
