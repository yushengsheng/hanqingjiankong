package webpanel

import (
	"context"
	"net/http"
	"strings"
	"time"

	"marketwatch/internal/model"
	"marketwatch/internal/telegram"
)

// Only these flags leave the server. The credentials are write-only.
type telegramSummary struct {
	Configured bool `json:"configured"`
	Enabled    bool `json:"enabled"`
	SyncAll    bool `json:"sync_all"`
}

type telegramTest struct {
	busy  bool
	until time.Time
	send  func(context.Context, telegram.Settings) model.TelegramResult
}

// Called with Panel.mu held. Keep the webhook configuration and all other secrets intact.
func (p *Panel) saveTelegram(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision string `json:"revision"`
		Enabled  *bool  `json:"enabled"`
		SyncAll  *bool  `json:"sync_all"`
		BotToken string `json:"bot_token"`
		ChatID   string `json:"chat_id"`
		Clear    bool   `json:"clear"`
	}
	if err := decodeStrict(w, r, &body); err != nil {
		reject(w, http.StatusBadRequest, err.Error())
		return
	}
	if body.Revision != p.revision {
		reject(w, http.StatusConflict, "配置已变化，请刷新后再保存")
		return
	}
	if p.telegramTest.busy {
		reject(w, http.StatusTooManyRequests, "正在发送测试，请稍后保存")
		return
	}
	tg := telegram.FromSecrets(p.secrets)
	if body.Clear {
		if body.BotToken != "" || body.ChatID != "" || body.Enabled != nil && *body.Enabled {
			reject(w, http.StatusBadRequest, "清除配置时不能同时启用或填写凭据")
			return
		}
		tg = telegram.FromSecrets(nil)
	} else {
		if body.Enabled == nil || body.SyncAll == nil {
			reject(w, http.StatusBadRequest, "请指定是否开启和同步警报")
			return
		}
		tg.Enabled, tg.SyncAll = *body.Enabled, *body.SyncAll
		if v := strings.TrimSpace(body.BotToken); v != "" {
			tg.BotToken = v
		}
		if v := strings.TrimSpace(body.ChatID); v != "" {
			tg.ChatID = v
		}
	}
	if err := tg.Validate(); err != nil {
		reject(w, http.StatusBadRequest, "请检查 Telegram 机器人令牌和数字聊天 ID")
		return
	}
	values := cloneSecrets(p.secrets)
	tg.Store(values)
	p.saveCandidate(w, p.cfg, values, "配置无效", "Telegram 设置已保存")
}

// Entered with Panel.mu held. Never hold the panel lock during network I/O.
func (p *Panel) testTelegram(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision string `json:"revision"`
		Confirm  bool   `json:"confirm"`
	}
	if err := decodeStrict(w, r, &body); err != nil || !body.Confirm {
		reject(w, http.StatusBadRequest, "请确认发送一条真实的 Telegram 测试消息")
		return
	}
	if body.Revision != p.revision {
		reject(w, http.StatusConflict, "配置已变化，请刷新后再测试")
		return
	}
	tg := telegram.FromSecrets(p.secrets)
	if !tg.Configured() || tg.Validate() != nil {
		reject(w, http.StatusBadRequest, "请先保存 Telegram 配置")
		return
	}
	test := &p.telegramTest
	if test.busy || time.Now().Before(test.until) {
		reject(w, http.StatusTooManyRequests, "正在测试或处于冷却期，请稍后再试")
		return
	}
	send := test.send
	if send == nil {
		send = func(ctx context.Context, destination telegram.Settings) model.TelegramResult {
			return telegram.New(destination).Test(ctx)
		}
	}
	test.busy = true
	test.until = time.Now().Add(30 * time.Second)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	result := func() model.TelegramResult {
		p.mu.Unlock()
		defer func() {
			p.mu.Lock()
			test.busy = false
		}()
		return send(ctx, tg)
	}()
	switch result.Status {
	case "accepted", "failed":
	case "rate_limited":
		if until := time.Now().Add(result.RetryAfter); until.After(test.until) {
			test.until = until
		}
	case "retryable":
		result.Status = "failed"
	default:
		result.Status = "unknown"
	}
	reply(w, http.StatusOK, map[string]string{"status": result.Status})
}
