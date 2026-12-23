package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/telegram"
)

func telegramFixture(t *testing.T, handler http.HandlerFunc) (config.Config, map[string]string) {
	t.Helper()
	cfg := testConfig(t)
	cfg.DryRun = false
	cfg.Database = filepath.Join(t.TempDir(), "notifications.db")
	cfg.Binance.BaseURL = triggerFeed(t).URL
	cfg.Webhook.AllowHTTP = true
	cfg.Webhook.Timeout = 10 * time.Second
	receiver := httptest.NewServer(handler)
	t.Cleanup(receiver.Close)
	settings := telegram.Settings{
		Enabled: true, SyncAll: true,
		BotToken: strconv.Itoa(1<<16) + ":" + strings.Repeat("fixture", 5),
		ChatID:   strconv.Itoa(1),
	}
	values := map[string]string{cfg.Endpoints[0].URLEnv: receiver.URL, cfg.Endpoints[0].HeadersEnv: ""}
	settings.Store(values)
	return cfg, values
}

// Leave workers stopped until the test has replaced the Telegram client.
func prepareTelegramController(t *testing.T, cfg config.Config, values map[string]string) *Controller {
	t.Helper()
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), values, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if !c.closed {
			c.active.close()
		}
	})
	return c
}

func requireNoTelegramReplay(t *testing.T, c *Controller, route string) {
	t.Helper()
	if err := c.active.db.DeliverTelegram(t.Context(), route, time.Now().UTC(), func(context.Context, model.Event) model.TelegramResult {
		t.Fatal("replayed a previous alert")
		return model.TelegramResult{}
	}); err != nil {
		t.Fatal(err)
	}
}

func TestLiveTelegramAndWebhookSendSameAlertIndependently(t *testing.T) {
	release := make(chan struct{})
	webhookEvent, telegramEvent := make(chan model.Event, 1), make(chan model.Event, 1)
	var webhooks, messages atomic.Int32
	cfg, values := telegramFixture(t, func(w http.ResponseWriter, r *http.Request) {
		webhooks.Add(1)
		var event model.Event
		if err := json.NewDecoder(r.Body).Decode(&event); err != nil {
			t.Error(err)
			return
		}
		webhookEvent <- event
		select {
		case <-release:
			w.WriteHeader(http.StatusNoContent)
		case <-r.Context().Done():
		}
	})
	c := prepareTelegramController(t, cfg, values)
	if c.active.sendTelegram == nil || c.active.telegramRoute == "" {
		t.Fatal("missing live Telegram sender")
	}
	c.active.sendTelegram = func(ctx context.Context, event model.Event) model.TelegramResult {
		messages.Add(1)
		telegramEvent <- event
		select {
		case <-release:
			return model.TelegramResult{Status: "accepted"}
		case <-ctx.Done():
			return model.TelegramResult{Status: "unknown"}
		}
	}
	cancel := runController(t, c)
	// Both callbacks must start before either one is allowed to complete.
	waitFor(t, func() bool { return len(webhookEvent) == 1 && len(telegramEvent) == 1 })
	hook, message := <-webhookEvent, <-telegramEvent
	close(release)
	if hook.ID == "" || hook.ID != message.ID || hook.RuleID != message.RuleID || message.Test || message.Symbol != "BTCUSDT" {
		t.Fatal("Telegram and Webhook received different alerts")
	}
	waitFor(t, func() bool {
		events, err := c.active.db.RecentEvents(t.Context(), 2)
		return err == nil && len(events) == 1 && events[0].WebhookStatus == "accepted"
	})
	cancel()
	waitFor(t, func() bool { return !statusMap(t, c)["running"].(bool) })

	restarted := prepareTelegramController(t, cfg, values)
	restarted.tick(t.Context(), restarted.active)
	requireNoTelegramReplay(t, restarted, restarted.active.telegramRoute)
	if err := restarted.active.monitor.Deliver(t.Context(), time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if webhooks.Load() != 1 || messages.Load() != 1 {
		t.Fatal("restart duplicated delivery")
	}
}

func TestTelegramChangePreservesPendingWebhook(t *testing.T) {
	for _, action := range []string{"disable", "change_target", "stop_sync"} {
		t.Run(action, func(t *testing.T) {
			var calls atomic.Int32
			cfg, values := telegramFixture(t, func(w http.ResponseWriter, _ *http.Request) {
				calls.Add(1)
				w.WriteHeader(http.StatusNoContent)
			})
			c := prepareTelegramController(t, cfg, values)
			c.tick(t.Context(), c.active)
			original := c.active.telegramRoute
			settings := telegram.FromSecrets(values)
			switch action {
			case "change_target":
				settings.ChatID = strconv.Itoa(2)
			case "disable":
				settings.Enabled = false
			case "stop_sync":
				settings.SyncAll = false
			}
			next := cloneValues(values)
			settings.Store(next)
			if err := c.Apply(cfg, next, nil); err != nil {
				t.Fatal(err)
			}
			if c.active.telegramRoute == original || (c.active.sendTelegram != nil) != settings.Active() {
				t.Fatal("Telegram setting did not take effect")
			}
			requireNoTelegramReplay(t, c, c.active.telegramRoute)
			if err := c.Apply(cfg, values, nil); err != nil {
				t.Fatal(err)
			}
			requireNoTelegramReplay(t, c, original)
			if err := c.active.monitor.Deliver(t.Context(), time.Now().UTC()); err != nil || calls.Load() != 1 {
				t.Fatalf("changing Telegram affected pending webhook: %v", err)
			}
		})
	}
}

func TestDryRunAndEnablingTelegramNeverReplayEarlierAlerts(t *testing.T) {
	var calls atomic.Int32
	cfg, values := telegramFixture(t, func(w http.ResponseWriter, _ *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	cfg.DryRun = true
	c := prepareTelegramController(t, cfg, values)
	route := telegram.FromSecrets(values).Route()
	c.tick(t.Context(), c.active)
	events, err := c.active.db.RecentEvents(t.Context(), 2)
	if err != nil || len(events) != 1 || !events[0].Test || c.active.sendTelegram != nil || c.active.telegramRoute != "" {
		t.Fatal("dry run did not isolate the test alert")
	}
	requireNoTelegramReplay(t, c, route)
	if err := c.active.monitor.Deliver(t.Context(), time.Now().UTC()); err != nil || calls.Load() != 0 {
		t.Fatal("dry run sent a webhook")
	}
	cfg.DryRun = false
	disabled := cloneValues(values)
	telegram.Settings{SyncAll: true}.Store(disabled)
	if err := c.Apply(cfg, disabled, nil); err != nil {
		t.Fatal(err)
	}
	c.tick(t.Context(), c.active)
	if err := c.Apply(cfg, values, nil); err != nil {
		t.Fatal(err)
	}
	requireNoTelegramReplay(t, c, route)
	if err := c.active.monitor.Deliver(t.Context(), time.Now().UTC()); err != nil || calls.Load() != 1 {
		t.Fatal("enabling Telegram changed delivery of an earlier webhook")
	}
}
