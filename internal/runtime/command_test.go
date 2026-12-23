package runtime

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/monitor"
	"marketwatch/internal/store"
	"marketwatch/internal/telegram"
)

func TestCommandPreflightAndOnceLeavePanelQueueIntact(t *testing.T) {
	var deliveries atomic.Int32
	cfg, values := telegramFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		deliveries.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	for _, name := range []string{cfg.Endpoints[0].URLEnv, cfg.Endpoints[0].HeadersEnv} {
		t.Setenv(name, values[name])
	}
	plan, err := PrepareCommand(cfg, "config.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(cfg.Database); !os.IsNotExist(err) || deliveries.Load() != 0 {
		t.Fatal("preflight created database or sent alert")
	}

	// A previous panel process has a pending Telegram notification.
	db, err := store.Open(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	route := telegram.FromSecrets(values).Route()
	now := time.Now().UTC()
	rule := cfg.Rules[0]
	q := model.Quote{Market: rule.Market, Symbol: rule.Symbol, Price: 110, Feed: "spot", Time: now}
	a := q
	a.Price, a.Time = 100, now.Add(-rule.Window)
	event, err := db.WithTelegram(route).Evaluate(t.Context(), rule, q, a, now, time.Minute, false)
	db.Close()
	if err != nil || event == nil {
		t.Fatal("failed to stage event")
	}

	var polls int
	err = plan.Run(t.Context(), slog.New(slog.NewTextHandler(io.Discard, nil)), "test", true, func(results []monitor.Result, quotes []monitor.Observation) {
		polls++
		if len(results) != 1 || len(quotes) != 1 {
			t.Error("incomplete poll")
		}
	})
	if err != nil || polls != 1 || deliveries.Load() != 1 {
		t.Fatalf("expected one poll and one webhook, got %d and %d", polls, deliveries.Load())
	}
	db, err = store.Open(cfg.Database)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	sent := ""
	err = db.DeliverTelegram(t.Context(), route, time.Now().UTC(), func(_ context.Context, e model.Event) model.TelegramResult {
		sent = e.ID
		return model.TelegramResult{Status: "accepted"}
	})
	if err != nil || sent != event.ID {
		t.Fatal("command consumed or cancelled Telegram job")
	}
}

func TestCommandAndPanelOwnSameDatabaseLock(t *testing.T) {
	cfg := testConfig(t)
	cfg.Binance.BaseURL = triggerFeed(t).URL
	cfg.Database = "monitor.db"
	configPath := filepath.Join(t.TempDir(), "config.yaml")
	plan, err := PrepareCommand(cfg, configPath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	polls := 0
	err = plan.Run(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), "test", false, func([]monitor.Result, []monitor.Observation) {
		polls++
		defer cancel()
		other, lockErr := New(cfg, configPath, nil, nil, nil)
		if lockErr == nil {
			other.active.close()
			t.Error("panel acquired active CLI lock")
		}
	})
	if err != nil || polls != 1 {
		t.Fatal("command did not exit after cancellation")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(configPath), "monitor.db.dry-run")); err != nil {
		t.Fatal("command selected wrong store")
	}
	other, err := New(cfg, configPath, nil, nil, nil)
	if err != nil {
		t.Fatal("command leaked lock")
	}
	other.active.close()
}
