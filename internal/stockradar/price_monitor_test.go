package stockradar

import (
	"context"
	"testing"
	"time"

	"marketwatch/internal/extreme"
	"marketwatch/internal/model"
)

func TestPriceMonitorUsesAvailableSymbolsAcrossActiveSessions(t *testing.T) {
	start := time.UnixMilli(1795222809000)
	var events []model.Event
	cfg := extreme.DefaultConfig()
	s := New("", nil, func() extreme.Config { return cfg }, recorderFunc(func(_ context.Context, e model.Event) error {
		events = append(events, e)
		return nil
	}), nil)
	if err := s.replaceCatalog([]byte(`{"symbols":[{"symbol":"AAPL"},{"symbol":"BRK/B"},{"symbol":"SPY"},{"symbol":"QQQ"}]}`), start); err != nil {
		t.Fatal(err)
	}
	s.setConnected(true)
	for i, phase := range []string{"ON", "PRE", "O", "POST", "POST", "POST"} {
		at := start.Add(time.Duration(i) * time.Minute)
		up, down := "100", "100"
		if i == 5 {
			up, down = "125", "75"
		}
		s.ingest(priceFrame("AAPL", up, phase, at.UnixMilli()), at)
		s.ingest(priceFrame("BRK/B", down, phase, at.UnixMilli()), at)
	}
	now := start.Add(5 * time.Minute)
	s.ingest(priceFrame("SPY", "450", "POST", now.Add(-15*time.Minute).UnixMilli()), now)
	v := s.statusAt(now)
	if !v.AlertsReady || v.FreshCount != 2 || v.HistoricalCount != 1 || v.UnavailableCount != 1 {
		t.Fatalf("price-only stock coverage: %+v", v)
	}
	if a, b := v.Gainers["5m"], v.Losers["5m"]; len(a) != 1 || a[0].Symbol != "AAPL" || len(b) != 1 || b[0].Symbol != "BRK/B" {
		t.Fatalf("missing isolated gain/loss boards: %+v %+v", a, b)
	}
	if row := s.listAt("SPY", 0, 1, now).Items[0]; row.State != "historical" || row.Price != 450 || row.QuoteTime != formatTime(now.Add(-15*time.Minute)) {
		t.Fatalf("delayed quote lost its true price or time: %+v", row)
	}
	cfg.NotifyWechat = false
	s.evaluate(context.Background(), now)
	if len(events) != 0 || len(s.statusAt(now).Gainers["5m"]) != 1 {
		t.Fatal("mute must prevent notification without stopping the boards")
	}
	cfg.NotifyWechat = true
	s.evaluate(context.Background(), now)
	s.evaluate(context.Background(), now)
	if len(events) != 2 || events[0].Direction != "up" || events[1].Direction != "down" || events[0].WebhookID != "" || events[1].WebhookID != "" {
		t.Fatalf("threshold and cooldown behavior: %+v", events)
	}
	closed := now.Add(time.Second)
	s.ingest(priceFrame("AAPL", "125", "C", now.UnixMilli()), closed)
	if row := s.listAt("AAPL", 0, 1, closed).Items[0]; row.State != "historical" || row.Price != 125 || row.QuoteTime != formatTime(now) {
		t.Fatalf("close must retain the last source quote: %+v", row)
	}
	if len(s.statusAt(closed).Gainers["5m"]) != 0 {
		t.Fatal("closed quote was ranked as current")
	}
	resume := closed.Add(time.Second)
	s.ingest(priceFrame("AAPL", "126", "PRE", resume.UnixMilli()), resume)
	if row := s.listAt("AAPL", 0, 1, resume).Items[0]; row.State != "fresh" || row.Price != 126 || row.QuoteTime != formatTime(resume) || len(s.statusAt(resume).Gainers["5m"]) != 1 {
		t.Fatalf("new quote did not resume cleanly: %+v", row)
	}
}
