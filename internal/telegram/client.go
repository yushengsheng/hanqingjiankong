package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"marketwatch/internal/model"
)

type Client struct {
	settings Settings
	http     *http.Client
}

func (Client) Format(f fmt.State, _ rune) { fmt.Fprint(f, "telegram.Client(redacted)") }

func New(s Settings) *Client {
	return &Client{settings: s, http: &http.Client{
		Timeout:       8 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) Send(ctx context.Context, e model.Event) model.TelegramResult {
	expiry := e.TelegramDeadline()
	if !c.settings.Active() || e.Test || !expiry.After(time.Now()) {
		return model.TelegramResult{Status: "failed"}
	}
	text := formatAlert(e)
	if text == "" {
		return model.TelegramResult{Status: "failed"}
	}
	ctx, cancel := context.WithDeadline(ctx, expiry)
	defer cancel()
	return c.post(ctx, text)
}

// Test is an explicit user action and does not change automatic delivery.
func (c *Client) Test(ctx context.Context) model.TelegramResult {
	if !c.settings.Configured() {
		return model.TelegramResult{Status: "failed"}
	}
	return c.post(ctx, "【行情监控】Telegram 连通测试\n已连接通知渠道。本次测试不会触发 Webhook。")
}

func (c *Client) post(ctx context.Context, text string) model.TelegramResult {
	id, _ := strconv.ParseInt(c.settings.ChatID, 10, 64)
	body, err := json.Marshal(map[string]any{
		"chat_id": id, "text": text,
		"link_preview_options": map[string]bool{"is_disabled": true},
	})
	if err != nil {
		return model.TelegramResult{Status: "failed"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.telegram.org/bot"+c.settings.BotToken+"/sendMessage", bytes.NewReader(body))
	if err != nil {
		return model.TelegramResult{Status: "failed"}
	}
	req.GetBody = nil
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		// Only a failed dial proves that no POST was sent. URL errors also
		// contain the token, so never propagate them or response bodies.
		var op *net.OpError
		if errors.As(err, &op) && op.Op == "dial" {
			return model.TelegramResult{Status: "retryable"}
		}
		return model.TelegramResult{Status: "unknown"}
	}
	defer resp.Body.Close()
	const maxResponse = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil || len(raw) > maxResponse {
		return model.TelegramResult{Status: "unknown"}
	}
	return checkResponse(resp.StatusCode, raw, id)
}

func checkResponse(status int, raw []byte, id int64) model.TelegramResult {
	var ack struct {
		OK        *bool `json:"ok"`
		ErrorCode int   `json:"error_code"`
		Result    struct {
			MessageID int64 `json:"message_id"`
			Chat      struct {
				ID   int64  `json:"id"`
				Type string `json:"type"`
			} `json:"chat"`
		} `json:"result"`
		Parameters struct {
			RetryAfter json.RawMessage `json:"retry_after"`
		} `json:"parameters"`
	}
	if json.Unmarshal(raw, &ack) != nil || ack.OK == nil {
		return model.TelegramResult{Status: "unknown"}
	}
	if *ack.OK {
		chat := ack.Result.Chat
		validType := id > 0 && chat.Type == "private" || id < 0 && (chat.Type == "group" || chat.Type == "supergroup")
		if status == http.StatusOK && ack.Result.MessageID > 0 && chat.ID == id && validType {
			return model.TelegramResult{Status: "accepted"}
		}
	} else if ack.ErrorCode == status {
		switch status {
		case http.StatusTooManyRequests:
			result := model.TelegramResult{Status: "rate_limited"}
			seconds, err := strconv.ParseInt(string(ack.Parameters.RetryAfter), 10, 64)
			if err == nil && seconds > 0 && seconds <= int64((1<<63-1)/time.Second) {
				result.RetryAfter = time.Duration(seconds) * time.Second
			}
			return result
		case http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
			return model.TelegramResult{Status: "failed"}
		}
	}
	return model.TelegramResult{Status: "unknown"}
}
