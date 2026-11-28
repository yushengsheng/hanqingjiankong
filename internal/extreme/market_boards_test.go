package extreme

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestRankingsRetainSpotLeadersBehindFutures(t *testing.T) {
	c := DefaultConfig()
	c.NotifyWechat = false
	s := NewScanner(c, nil, nil)
	now := time.Now()
	s.spotConnected, s.futuresConnected = true, true
	for i := range 25 {
		market, sim := "binance", 2.0
		if i < 15 {
			market, sim = "binance_futures", 100.0
		}
		sym := fmt.Sprintf("A%dUSDT", i)
		s.coins[market+":"+sym] = &CoinData{Market: market, Symbol: sym, Price: 100 + sim, QuoteTime: now, LastReceive: now, Eligible: true, Open24h: 100, OpenTime: now.Add(-24 * time.Hour), CloseTime: now}
	}
	s.sampleAndEvaluate(context.Background(), now)
	v := s.Status()
	if len(v.Gainers["24h"]) != 10 {
		t.Fatalf("invalid combined board: %+v", v.Gainers)
	}
	for _, r := range v.Gainers["24h"] {
		if !strings.HasSuffix(r.Market, "_futures") {
			t.Fatal("fixture must exclude spot from combined board")
		}
	}
	if len(v.SpotGainers["24h"]) != 10 || len(v.FuturesGainers["24h"]) != 10 {
		t.Fatal("standalone markets must retain their own ten rows")
	}
}

func TestMarketRankingsSeparateSignsByWindow(t *testing.T) {
	c := DefaultConfig()
	c.NotifyWechat = false
	s := NewScanner(c, nil, nil)
	now := time.Now().UTC().Truncate(time.Millisecond)
	s.spotConnected, s.futuresConnected = true, true
	for i, market := range []string{"binance", "binance_futures"} {
		for _, fixture := range []struct {
			symbol         string
			open, anchor5m float64
		}{
			{"UPUSDT", 80, 125},
			{"DOWNUSDT", 125, 80},
			{"FLATUSDT", 100, 100},
		} {
			s.coins[market+":"+fixture.symbol] = &CoinData{
				Market: market, Symbol: fixture.symbol, Price: 100, Volume24h: float64(i+1) * 12345,
				QuoteTime: now, LastReceive: now, Eligible: true,
				Open24h: fixture.open, OpenTime: now.Add(-24 * time.Hour), CloseTime: now,
				History: []PricePoint{
					{Time: now.Add(-4 * time.Hour).Unix(), Price: 100},
					{Time: now.Add(-time.Hour).Unix(), Price: 100},
					{Time: now.Add(-5 * time.Minute).Unix(), Price: fixture.anchor5m},
				},
			}
		}
	}
	s.sampleAndEvaluate(context.Background(), now)
	v := s.Status()
	for _, window := range []string{"5m", "1h", "4h", "24h"} {
		if len(v.Gainers[window]) != 6 || len(v.Losers[window]) != 6 {
			t.Errorf("legacy %s boards must still include all signs: gainers=%+v losers=%+v", window, v.Gainers[window], v.Losers[window])
		}
	}
	for _, board := range []struct {
		name, market string
		volume       float64
		ranks        func(StatusView) map[string][]RankItem
		dailyGain    bool
	}{
		{"spot gainers", "binance", 12345, func(v StatusView) map[string][]RankItem { return v.SpotGainers }, true},
		{"spot losers", "binance", 12345, func(v StatusView) map[string][]RankItem { return v.SpotLosers }, false},
		{"futures gainers", "binance_futures", 24690, func(v StatusView) map[string][]RankItem { return v.FuturesGainers }, true},
		{"futures losers", "binance_futures", 24690, func(v StatusView) map[string][]RankItem { return v.FuturesLosers }, false},
	} {
		t.Run(board.name, func(t *testing.T) {
			up := RankItem{Symbol: "UPUSDT", Market: board.market, Price: 100, Volume24h: board.volume,
				QuoteTime: now.Format(time.RFC3339Nano), Has5m: true, Has1h: true, Has4h: true, Has24h: true,
				Change5m: -20, Change24h: 25}
			down := up
			down.Symbol, down.Change5m, down.Change24h = "DOWNUSDT", 25, -20
			short, daily := down, up
			if !board.dailyGain {
				short, daily = up, down
			}
			short.Change, daily.Change = short.Change5m, daily.Change24h
			check := func(ranks map[string][]RankItem) {
				t.Helper()
				for window, want := range map[string]RankItem{"5m": short, "24h": daily} {
					if got := ranks[window]; len(got) != 1 || got[0] != want {
						t.Errorf("%s = %+v, want just %+v", window, got, want)
					}
				}
				for _, window := range []string{"1h", "4h"} {
					if got := ranks[window]; len(got) != 0 {
						t.Errorf("%s board must exclude flat changes, got %+v", window, got)
					}
				}
			}
			ranks := board.ranks(v)
			check(ranks)
			if t.Failed() {
				return
			}
			ranks["24h"][0] = RankItem{}
			delete(ranks, "5m")
			check(board.ranks(s.Status()))
		})
	}
}
