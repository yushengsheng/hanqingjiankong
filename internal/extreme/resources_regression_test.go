package extreme

import (
	"context"
	"fmt"
	"testing"
	"time"
)

func TestInactiveCoinsHistoriesAndExpiredCooldownsAreCollected(t *testing.T) {
	now := time.Now()
	s := NewScanner(DefaultConfig(), nil, nil)
	s.coins["binance:OLDUSDT"] = &CoinData{Symbol: "OLDUSDT", Market: "binance", Price: 100, QuoteTime: now.Add(-30 * 24 * time.Hour), LastReceive: now.Add(-30 * 24 * time.Hour), History: []PricePoint{{Time: now.Add(-30 * 24 * time.Hour).Unix(), Price: 100}}}
	s.coins["binance:STALEUSDT"] = &CoinData{Symbol: "STALEUSDT", Market: "binance", Price: 100, QuoteTime: now.Add(-3 * time.Minute), LastReceive: now.Add(-3 * time.Minute), History: []PricePoint{{Time: now.Add(-24 * time.Hour).Unix(), Price: 100}}}
	s.lastAlerts["OLDUSDT:24h"] = now.Add(-5 * time.Hour)
	s.lastAlerts["ACTIVEUSDT:1h"] = now.Add(-time.Hour)
	s.sampleAndEvaluate(context.Background(), now)
	if _, ok := s.coins["binance:OLDUSDT"]; ok {
		t.Error("long-inactive coin not collected")
	}
	if len(s.coins["binance:STALEUSDT"].History) != 0 {
		t.Error("stale coin skipped history reclamation")
	}
	if _, ok := s.lastAlerts["OLDUSDT:24h"]; ok {
		t.Error("expired cooldown not collected")
	}
	if _, ok := s.lastAlerts["ACTIVEUSDT:1h"]; !ok {
		t.Error("active cooldown collected early")
	}
}

func TestHistoryHasHardBoundWithoutGrowingBackingArray(t *testing.T) {
	s, now := alertScanner(t, nil)
	coin := s.coins["binance:BTCUSDT"]
	coin.History = make([]PricePoint, 10000)
	for i := range coin.History {
		coin.History[i] = PricePoint{Time: now.Unix() - int64(10000-i), Price: 100}
	}
	s.sampleAndEvaluate(context.Background(), now)
	if len(coin.History) > 3062 || cap(coin.History) > 3062 {
		t.Fatalf("history remains unbounded: len=%d cap=%d", len(coin.History), cap(coin.History))
	}
	initialCap := cap(coin.History)
	for i := 1; i <= 2000; i++ {
		at := now.Add(time.Duration(i) * 5 * time.Second)
		coin.QuoteTime, coin.LastReceive = at, at
		s.sampleAndEvaluate(context.Background(), at)
	}
	if len(coin.History) > 3062 || cap(coin.History) != initialCap {
		t.Errorf("history reallocates/grows with runtime: len=%d cap=%d initial=%d", len(coin.History), cap(coin.History), initialCap)
	}
}

func TestTopRanksHaveBoundedBackingCapacity(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	s := NewScanner(DefaultConfig(), nil, nil)
	s.setConnected("spot", true)
	for i := 0; i < 100; i++ {
		symbol := fmt.Sprintf("COIN%dUSDT", i)
		_ = s.handleSpotMessage(tickerFrame(symbol, fmt.Sprint(100+i), "100", "1", now.UnixMilli(), now.Add(-time.Hour).UnixMilli(), now.UnixMilli()))
	}
	s.sampleAndEvaluate(context.Background(), now)
	gainers, losers := s.gainers["24h"], s.losers["24h"]
	if len(gainers) != 10 || len(losers) != 10 {
		t.Fatalf("wrong Top10 length: %d/%d", len(gainers), len(losers))
	}
	if cap(gainers) > 10 || cap(losers) > 10 {
		t.Errorf("Top10 retains full-universe backing arrays: cap=%d/%d", cap(gainers), cap(losers))
	}
	if gainers[0].Symbol != "COIN99USDT" || losers[0].Symbol != "COIN0USDT" {
		t.Error("incorrect top/bottom selection")
	}
	for i := 1; i < 10; i++ {
		if gainers[i].Change > gainers[i-1].Change || losers[i].Change < losers[i-1].Change {
			t.Error("rank order incorrect")
		}
	}
}

func BenchmarkSampler1000(b *testing.B) {
	now := time.Now().Truncate(time.Millisecond)
	s := NewScanner(DefaultConfig(), nil, nil)
	s.setConnected("spot", true)
	for i := 0; i < 1000; i++ {
		symbol := fmt.Sprintf("COIN%dUSDT", i)
		_ = s.handleSpotMessage(tickerFrame(symbol, fmt.Sprint(100+i), "100", "1", now.UnixMilli(), now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli()))
		coin := s.coins["binance:"+symbol]
		coin.History = make([]PricePoint, 3061, 3062)
		for j := range coin.History {
			coin.History[j] = PricePoint{Time: now.Unix() - 15300 + int64(j*5), Price: 100}
		}
	}
	s.sampleAndEvaluate(context.Background(), now)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.sampleAndEvaluate(context.Background(), now)
	}
}
