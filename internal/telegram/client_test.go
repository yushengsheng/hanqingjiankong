package telegram

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"marketwatch/internal/model"
)

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	defer r.Body.Close()
	return f(r)
}

func liveEvent() model.Event {
	now := time.Now().UTC()
	return model.Event{
		ID: "fixture", Market: "binance", Symbol: "BTCUSDT", Window: "5m0s",
		Direction: "down", Change: -2.5, Threshold: 2, Price: 97.5, AnchorPrice: 100,
		WebhookID: "private-destination", RuleID: "private-rule", Message: "private-note",
		CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	}
}

func success(id, kind string) string {
	return fmt.Sprintf(`{"ok":true,"result":{"message_id":1,"chat":{"id":%s,"type":%q}}}`, id, kind)
}

func TestSendPrivateAndGroup(t *testing.T) {
	for _, kind := range []string{"private", "group", "supergroup"} {
		s := sampleSettings()
		if kind != "private" {
			s.ChatID = "-" + s.ChatID
		}
		c := New(s)
		event := liveEvent()
		calls := 0
		c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.Method != "POST" || r.URL.Scheme != "https" || r.URL.Host != "api.telegram.org" || r.URL.Path != "/bot"+s.BotToken+"/sendMessage" || r.GetBody != nil {
				t.Fatal("invalid Telegram POST")
			}
			var payload struct {
				ChatID  json.Number `json:"chat_id"`
				Text    string      `json:"text"`
				Preview struct {
					Disabled bool `json:"is_disabled"`
				} `json:"link_preview_options"`
			}
			if json.NewDecoder(r.Body).Decode(&payload) != nil || payload.ChatID.String() != s.ChatID || !payload.Preview.Disabled {
				t.Fatal("incorrect Telegram body")
			}
			for _, want := range []string{"行情警报", event.Symbol, "5 分钟", "下跌 2.5%", "阈值 2%", "97.5 USDT", "100 USDT", "北京时间"} {
				if !strings.Contains(payload.Text, want) {
					t.Fatalf("missing alert detail %s", want)
				}
			}
			for _, omit := range []string{event.WebhookID, event.RuleID, event.Message, s.BotToken} {
				if strings.Contains(payload.Text, omit) {
					t.Fatal("unexpected sensitive data in Telegram message")
				}
			}
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(success(s.ChatID, kind)))}, nil
		})
		if c.Send(t.Context(), event).Status != "accepted" || calls != 1 {
			t.Fatalf("missing %s delivery", kind)
		}
	}
}

func TestEquityMessageAndTime(t *testing.T) {
	e := liveEvent()
	e.Market, e.Symbol, e.Feed = "alpaca", "AAPL", model.BinanceStockMidpointFeed
	e.Direction, e.Change, e.Price, e.Window = "up", 2.5, 102.5, "1h0m0s"
	e.CreatedAt = time.Date(2026, 1, 1, 17, 2, 3, 0, time.UTC)
	got := formatAlert(e)
	for _, want := range []string{"美股 AAPL", "1 小时内上涨 2.5%", "买卖中间价 102.5 USD", "北京时间 2026-01-02 01:02:03"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing stock detail %s", want)
		}
	}
	e.Feed = "binance-equity-perp-last"
	if !strings.Contains(formatAlert(e), "最新成交价 102.5 USDT") {
		t.Fatal("wrong currency for perpetual price")
	}
}

func TestDisabledDeliveryAndManualTest(t *testing.T) {
	s := sampleSettings()
	s.Enabled = false
	c := New(s)
	calls := 0
	c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		body, err := io.ReadAll(r.Body)
		if err != nil || !strings.Contains(string(body), "连通测试") {
			t.Fatal("not a test message")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(success(s.ChatID, "private")))}, nil
	})
	if c.Send(t.Context(), liveEvent()).Status != "failed" || calls != 0 || c.Test(t.Context()).Status != "accepted" || calls != 1 {
		t.Fatal("manual test must work separately from live synchronization")
	}
	c.settings = Settings{}
	if c.Test(t.Context()).Status != "failed" || calls != 1 {
		t.Fatal("unconfigured test should not send")
	}
}

func TestBlockedEventsNeverSend(t *testing.T) {
	c := New(sampleSettings())
	c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("unexpected outbound call")
		return nil, context.Canceled
	})
	for _, mutate := range []func(*model.Event){
		func(e *model.Event) { e.Test = true },
		func(e *model.Event) { e.ExpiresAt = time.Now().Add(-time.Second) },
		func(e *model.Event) { e.CreatedAt = time.Now().Add(-16 * time.Minute) },
		func(e *model.Event) { e.Direction = "up" },
		func(e *model.Event) { e.Change = math.NaN() },
		func(e *model.Event) { e.Symbol += "\nspoof" },
		func(e *model.Event) { e.Threshold = 3 },
	} {
		e := liveEvent()
		mutate(&e)
		if c.Send(t.Context(), e).Status != "failed" {
			t.Fatal("test, invalid or expired event accepted")
		}
	}
}

func TestResponsePolicy(t *testing.T) {
	s := sampleSettings()
	for _, tc := range []struct {
		name  string
		code  int
		body  string
		want  string
		delay time.Duration
	}{
		{"wrong chat", 200, success("7", "private"), "unknown", 0},
		{"incorrect type", 200, success(s.ChatID, "channel"), "unknown", 0},
		{"no message", 200, `{"ok":true,"result":{}}`, "unknown", 0},
		{"mixed status", 500, success(s.ChatID, "private"), "unknown", 0},
		{"unconfirmed", 403, `{"error_code":403}`, "unknown", 0},
		{"denied", 403, `{"ok":false,"error_code":403}`, "failed", 0},
		{"rate limit", 429, `{"ok":false,"error_code":429,"parameters":{"retry_after":90001}}`, "rate_limited", 90001 * time.Second},
		{"invalid delay", 429, `{"ok":false,"error_code":429,"parameters":{"retry_after":-1}}`, "rate_limited", 0},
		{"unconfirmed limit", 429, `{"ok":false,"error_code":400}`, "unknown", 0},
		{"redirect", 302, "", "unknown", 0},
		{"oversize", 200, success(s.ChatID, "private") + strings.Repeat(" ", 64<<10), "unknown", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New(s)
			calls := 0
			c.http.Transport = roundTrip(func(*http.Request) (*http.Response, error) {
				calls++
				return &http.Response{StatusCode: tc.code, Header: http.Header{"Location": []string{"https://redirect.invalid/"}}, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})
			got := c.Test(t.Context())
			if calls != 1 || got.Status != tc.want || got.RetryAfter != tc.delay {
				t.Fatalf("unexpected result %s after %d attempts", got.Status, calls)
			}
		})
	}
}

func TestTransportAmbiguity(t *testing.T) {
	for _, tc := range []struct{ op, want string }{
		{"dial", "retryable"}, {"write", "unknown"}, {"read", "unknown"},
	} {
		c := New(sampleSettings())
		c.http.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
			return nil, &net.OpError{Op: tc.op, Net: "tcp", Err: errors.New(r.URL.String())}
		})
		got := c.Send(t.Context(), liveEvent())
		if got.Status != tc.want {
			t.Fatal("unsafe handling of transport failure")
		}
	}
}
