package extreme

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDefaultSpotStreamUsesSupportedRollingOneDay(t *testing.T) {
	s := NewScanner(DefaultConfig(), nil, nil)
	u, _ := s.URLs()
	if strings.Contains(u, "!ticker@arr") || !strings.Contains(u, "!ticker_1d@arr") {
		t.Fatalf("spot default is retired !ticker@arr rather than supported !ticker_1d@arr: %s", u)
	}
}
func TestSpotRollingOneDayKeepsRealStatisticsOpenClose(t *testing.T) {
	now := time.Now().Truncate(time.Millisecond)
	s := NewScanner(DefaultConfig(), nil, nil)
	s.setConnected("spot", true)
	open := now.Add(-24 * time.Hour).Truncate(time.Minute)
	b, _ := json.Marshal([]map[string]any{{"e": "1dTicker", "E": now.UnixMilli(), "s": "BTCUSDT", "c": "101", "o": "100", "q": "10000", "O": open.UnixMilli(), "C": now.UnixMilli()}})
	if err := s.handleSpotMessage(b); err != nil {
		t.Fatal(err)
	}
	s.sampleAndEvaluate(nil, now)
	st := s.Status()
	if st.SpotCount != 1 || len(st.Gainers["24h"]) != 1 {
		t.Fatalf("supported 1dTicker was discarded: spot %d ranks %d", st.SpotCount, len(st.Gainers["24h"]))
	}
	if !s.coins["binance:BTCUSDT"].Time24h.Equal(open) {
		t.Fatal("actual minute-aligned O replaced by synthetic time")
	}
	f := NewScanner(DefaultConfig(), nil, nil)
	f.setConnected("futures", true)
	if err := f.handleFuturesMessage(b); err != nil {
		t.Fatal(err)
	}
	if len(f.coins) != 0 {
		t.Fatal("futures wrongly accepted spot-only 1dTicker")
	}
}
