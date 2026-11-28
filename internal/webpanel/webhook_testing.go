package webpanel

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/webhook"
)

type webhookTestResult struct {
	RequestID  string     `json:"request_id"`
	WebhookID  string     `json:"webhook_id"`
	EventID    string     `json:"event_id"`
	Revision   string     `json:"revision"`
	Status     string     `json:"status"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Message    string     `json:"message"`
	HTTPStatus int        `json:"http_status,omitempty"`
}

// webhookTestEndpoint selects a saved endpoint without ever falling back for modern configs.
func (p *Panel) webhookTestEndpoint(id string) (config.Endpoint, bool) {
	if p.cfg.Alerts == nil {
		if id != "" && id != "default" {
			return config.Endpoint{}, false
		}
		return config.Endpoint{ID: "default", URLEnv: p.cfg.Webhook.URLEnv, HeadersEnv: p.cfg.Webhook.HeadersEnv}, true
	}
	if id == "" {
		return config.Endpoint{}, false
	}
	for _, e := range p.cfg.Endpoints {
		if e.ID == id {
			return e, true
		}
	}
	return config.Endpoint{}, false
}

// webhookStatus returns a detached snapshot while Panel.mu is held.
func (p *Panel) webhookStatus(target ...string) map[string]any {
	id := ""
	if len(target) > 0 {
		id = target[0]
	}
	endpoint, _ := p.webhookTestEndpoint(id)
	var last *webhookTestResult
	if p.lastWebhookTest != nil && p.lastWebhookTest.WebhookID == endpoint.ID {
		copy := *p.lastWebhookTest
		last = &copy
	}
	for _, previous := range p.webhookTests {
		if previous.WebhookID == endpoint.ID && (last == nil || previous.StartedAt.After(last.StartedAt)) {
			copy := previous
			last = &copy
		}
	}
	cooldown := 0
	if left := time.Until(p.webhookTestUntil); left > 0 {
		cooldown = int((left + time.Second - 1) / time.Second)
	}
	doc := map[string]any{"configured": endpoint.ID != "" && effective(p.secrets, endpoint.URLEnv) != "", "dry_run": p.cfg.DryRun, "revision": p.revision, "last_test": last, "cooldown_seconds": cooldown}
	// Preserve the exact legacy status shape when no target was requested.
	if p.cfg.Alerts != nil || len(target) > 0 && target[0] != "" {
		doc["webhook_id"] = endpoint.ID
	}
	return doc
}

// manualWebhookTest is entered with Panel.mu held and releases it on every path.
func (p *Panel) manualWebhookTest(w http.ResponseWriter, r *http.Request) {
	defer p.mu.Unlock()
	var body struct {
		Revision  string `json:"revision"`
		Confirm   bool   `json:"confirm"`
		RequestID string `json:"request_id"`
		WebhookID string `json:"webhook_id"`
	}
	if err := decodeAlertInput(w, r, &body); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if !body.Confirm {
		reject(w, 400, "请明确确认发送一次真实测试请求")
		return
	}
	if len(body.RequestID) == 0 || len(body.RequestID) > 128 || strings.IndexFunc(body.RequestID, func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_')
	}) >= 0 {
		reject(w, 400, "测试请求标识无效")
		return
	}
	// Normalize only the legacy omitted target; never fall back in modern mode.
	if p.cfg.Alerts == nil && body.WebhookID == "" {
		body.WebhookID = "default"
	}
	if previous, ok := p.webhookTests[body.RequestID]; ok {
		if previous.Revision != body.Revision || previous.WebhookID != body.WebhookID {
			reject(w, 409, "此测试标识属于另一配置，请重新加载")
			return
		}
		reply(w, 200, previous)
		return
	}
	if body.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再测试")
		return
	}
	endpoint, ok := p.webhookTestEndpoint(body.WebhookID)
	if !ok {
		reject(w, 400, "请选择已保存的Webhook目标")
		return
	}
	if p.webhookTestBusy || time.Now().Before(p.webhookTestUntil) {
		reject(w, 429, "正在测试或处于60秒冷却期，请稍后再试")
		return
	}
	rawURL := effective(p.secrets, endpoint.URLEnv)
	if rawURL == "" {
		reject(w, 400, "请先保存Webhook地址")
		return
	}
	headers := map[string]string{}
	if value := effective(p.secrets, endpoint.HeadersEnv); value != "" {
		if json.Unmarshal([]byte(value), &headers) != nil {
			reject(w, 400, "已保存Webhook请求头无效，请检查设置")
			return
		}
	}
	sender, err := webhook.New(rawURL, headers, p.cfg.Webhook.Timeout, p.cfg.Webhook.AllowHTTP)
	if err != nil {
		reject(w, 400, "已保存Webhook地址或请求头不安全，请检查设置")
		return
	}
	id, err := randomToken()
	if err != nil {
		reject(w, 500, "无法创建测试事件")
		return
	}
	now := time.Now().UTC()
	result := webhookTestResult{WebhookID: endpoint.ID, RequestID: body.RequestID, EventID: "manual-" + id, Revision: p.revision, Status: "sending", StartedAt: now, Message: "正在发送人工测试，电话是否拨通请自行确认"}
	p.lastWebhookTest = &result
	if p.webhookTests == nil {
		p.webhookTests = make(map[string]webhookTestResult)
	}
	if len(p.webhookTestOrder) >= 32 {
		delete(p.webhookTests, p.webhookTestOrder[0])
		p.webhookTestOrder = p.webhookTestOrder[1:]
	}
	p.webhookTests[body.RequestID] = result
	p.webhookTestOrder = append(p.webhookTestOrder, body.RequestID)
	p.webhookTestBusy = true
	p.webhookTestUntil = now.Add(time.Minute)
	event := model.Event{WebhookID: endpoint.ID, ID: result.EventID, Test: true, Message: "人工测试：这是手动Webhook连接测试，不是真实价格告警；数值0表示不适用。", RuleID: "manual-webhook-test", Market: "test", Symbol: "TEST", Direction: "test", Window: "0s", CreatedAt: now, ExpiresAt: now.Add(2 * time.Minute)}
	// All credentials and config are snapshotted before releasing the panel lock.
	p.mu.Unlock()
	err = sender.Send(r.Context(), event)
	p.mu.Lock()
	finished := time.Now().UTC()
	result.FinishedAt = &finished
	result.Status = "accepted"
	result.Message = "通知服务已接受HTTP请求，电话是否拨通请自行确认"
	if err != nil {
		result.Status = "unknown"
		result.Message = "测试结果未知，可能已送达，请先确认，勿重复测试"
		var deliveryErr *webhook.Error
		if errors.As(err, &deliveryErr) && deliveryErr.StatusCode != 0 {
			result.Status = "rejected"
			result.HTTPStatus = deliveryErr.StatusCode
			result.Message = "通知服务拒绝了HTTP请求，请检查服务设置；未自动重试"
		}
	}
	p.lastWebhookTest = &result
	p.webhookTests[body.RequestID] = result
	p.webhookTestBusy = false
	reply(w, 200, result)
}
