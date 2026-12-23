package webpanel

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/telegram"
)

func telegramFixture(t *testing.T, p *Panel) telegram.Settings {
	t.Helper()
	target := telegram.Settings{SyncAll: true, BotToken: fmt.Sprintf("%d:%s", 12345, strings.Repeat("a", 35)), ChatID: fmt.Sprint(-54321)}
	w := directAlertAPI(p, p.saveTelegram, string(mustJSON(map[string]any{
		"revision": p.revision, "enabled": false, "sync_all": true, "bot_token": target.BotToken, "chat_id": target.ChatID,
	})))
	if w.Code != 200 || strings.Contains(w.Body.String(), target.BotToken) || strings.Contains(w.Body.String(), target.ChatID) {
		t.Fatal("write-only setup failed")
	}
	return target
}

func TestTelegramSettingsArePrivateAndIndependent(t *testing.T) {
	p := savedDeskFixture(t)
	cookie, csrf := login(t, p)
	before := cloneSecrets(p.secrets)
	original := p.revision
	post := func(body map[string]any, code int) {
		t.Helper()
		if _, ok := body["revision"]; !ok {
			body["revision"] = p.revision
		}
		w := request(p, "POST", "/api/telegram", string(mustJSON(body)), cookie, csrf)
		if w.Code != code {
			t.Fatalf("save status %d, expected %d", w.Code, code)
		}
	}
	if p.publicSettings().Telegram != (telegramSummary{SyncAll: true}) {
		t.Fatal("unexpected initial Telegram settings")
	}
	post(map[string]any{"enabled": true, "sync_all": true}, 400)
	post(map[string]any{"enabled": false, "sync_all": true, "bot_token": "invalid"}, 400)
	if p.revision != original || !reflect.DeepEqual(before, p.secrets) {
		t.Fatal("invalid request changed saved settings")
	}
	target := telegramFixture(t, p)
	post(map[string]any{"revision": original, "enabled": true, "sync_all": true}, 409)
	post(map[string]any{"enabled": true, "sync_all": true, "bot_token": "", "chat_id": ""}, 200)
	target.Enabled = true
	w := request(p, "GET", "/api/settings", "", cookie, "")
	var data Settings
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &data) != nil || data.Telegram != (telegramSummary{true, true, true}) {
		t.Fatal("wrong public Telegram status")
	}
	for _, value := range []string{target.BotToken, target.ChatID, "bot_token", "chat_id", target.Route()} {
		if strings.Contains(w.Body.String(), value) {
			t.Fatal("public settings exposed Telegram configuration")
		}
	}
	data.PollInterval = "25s"
	if w := request(p, "POST", "/api/settings", string(mustJSON(data)), cookie, csrf); w.Code != 200 {
		t.Fatal("settings save failed")
	}
	if _, secrets, err := LoadManaged(p.opt.StatePath, p.cfg); err != nil || telegram.FromSecrets(secrets) != target {
		t.Fatal("saved Telegram configuration did not survive reload")
	}
	post(map[string]any{"enabled": true, "sync_all": false, "chat_id": "123"}, 200)
	target.SyncAll = false
	target.ChatID = "123"
	if got := telegram.FromSecrets(p.secrets); got != target || got.Active() {
		t.Fatal("pause or destination update failed")
	}
	post(map[string]any{"enabled": false, "sync_all": true, "clear": true}, 200)
	if !reflect.DeepEqual(p.secrets, before) || p.publicSettings().Telegram.Configured {
		t.Fatal("clear did not remove only Telegram settings")
	}
}

func TestTelegramTestRequiresConsentAndDoesNotLockPanel(t *testing.T) {
	p := savedDeskFixture(t)
	cookie, csrf := login(t, p)
	test := func(revision string, confirm bool) int {
		return request(p, "POST", "/api/telegram/test", string(mustJSON(map[string]any{"revision": revision, "confirm": confirm})), cookie, csrf).Code
	}
	if test(p.revision, true) != 400 {
		t.Fatal("missing configuration accepted")
	}
	target := telegramFixture(t, p)
	revision := p.revision
	if test(revision, false) != 400 || test("outdated", true) != 409 {
		t.Fatal("confirmation or revision check missing")
	}
	started := make(chan struct{})
	release := make(chan struct{})
	p.telegramTest.send = func(ctx context.Context, s telegram.Settings) model.TelegramResult {
		if s != target || s.Enabled {
			t.Error("test did not use saved destination")
		}
		close(started)
		select {
		case <-release:
		case <-ctx.Done():
			t.Error("test blocked on panel lock")
		}
		return model.TelegramResult{Status: "accepted"}
	}
	done := make(chan int, 1)
	go func() { done <- test(revision, true) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("test did not start")
	}
	if request(p, "GET", "/api/settings", "", cookie, "").Code != 200 || test(revision, true) != 429 {
		t.Fatal("concurrent test or panel read failed")
	}
	clear := string(mustJSON(map[string]any{"revision": revision, "clear": true}))
	if request(p, "POST", "/api/telegram", clear, cookie, csrf).Code != 429 {
		t.Fatal("changed destination during test")
	}
	close(release)
	if <-done != 200 || test(revision, true) != 429 || p.revision != revision {
		t.Fatal("test changed configuration or ignored cooldown")
	}
}
