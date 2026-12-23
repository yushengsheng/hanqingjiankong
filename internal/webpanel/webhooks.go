package webpanel

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"marketwatch/internal/config"
	"marketwatch/internal/webhook"
)

type WebhookForm struct {
	ID                string            `json:"id"`
	Name              string            `json:"name"`
	Configured        bool              `json:"configured"`
	HeadersConfigured bool              `json:"headers_configured"`
	URL               string            `json:"url,omitempty"`
	Headers           map[string]string `json:"headers,omitempty"`
}

// saveWebhooks runs under Panel.mu and never returns credential values.
func (p *Panel) saveWebhooks(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Revision string `json:"revision"`
		Webhooks *[]struct {
			ID      string            `json:"id"`
			Name    string            `json:"name"`
			URL     string            `json:"url"`
			Headers map[string]string `json:"headers"`
		} `json:"webhooks"`
	}
	if err := decodeStrict(w, r, &body); err != nil {
		reject(w, 400, err.Error())
		return
	}
	if body.Revision != p.revision {
		reject(w, 409, "配置已被修改，请重新加载后再保存")
		return
	}
	if body.Webhooks == nil || len(*body.Webhooks) > config.MaxEndpoints {
		reject(w, 400, "需要完整Webhook列表，最多20个目标")
		return
	}
	cfg := p.cfg
	old := map[string]config.Endpoint{}
	for _, e := range cfg.Endpoints {
		old[e.ID] = e
	}
	endpoints := []config.Endpoint{}
	secrets := cloneSecrets(p.secrets)
	seen := map[string]bool{}
	for _, f := range *body.Webhooks {
		if !config.ValidID(f.ID) || seen[f.ID] {
			reject(w, 400, "Webhook标识无效或重复")
			return
		}
		seen[f.ID] = true
		e, exists := old[f.ID]
		if !exists {
			if f.URL == "" {
				reject(w, 400, "新增Webhook必须填写URL")
				return
			}
			envID := strings.ReplaceAll(f.ID, "-", "")
			e = config.Endpoint{ID: f.ID, URLEnv: "MARKET_WEBHOOK_" + envID + "_URL", HeadersEnv: "MARKET_WEBHOOK_" + envID + "_HEADERS"}
			// Never inherit unrelated process credentials for a new destination.
			secrets[e.URLEnv] = ""
			secrets[e.HeadersEnv] = ""
		}
		e.Name = strings.TrimSpace(f.Name)
		if !config.ValidName(e.Name) {
			reject(w, 400, "Webhook名称需要1至80个字符")
			return
		}
		if f.URL != "" {
			secrets[e.URLEnv] = f.URL
		}
		if f.Headers != nil {
			raw, _ := json.Marshal(f.Headers)
			secrets[e.HeadersEnv] = string(raw)
		}
		if err := validateEndpoint(cfg, e, secrets, !exists); err != nil {
			reject(w, 400, err.Error())
			return
		}
		endpoints = append(endpoints, e)
	}
	for _, a := range cfg.Alerts {
		for _, s := range a.Strategies {
			if !seen[s.WebhookID] {
				reject(w, 400, "Webhook仍被警报使用，请先解除选择再删除")
				return
			}
		}
	}
	for _, template := range cfg.Templates {
		for _, s := range template.Strategies {
			if s.WebhookID != "" && !seen[s.WebhookID] {
				reject(w, 400, "通知渠道仍被模板使用，请先在模板中解除选择")
				return
			}
		}
	}
	if !seen[cfg.DefaultWebhookID] {
		cfg.DefaultWebhookID = ""
	}
	retainedKeys := map[string]bool{}
	for _, e := range endpoints {
		retainedKeys[e.URLEnv] = true
		retainedKeys[e.HeadersEnv] = true
	}
	for id, e := range old {
		if !seen[id] {
			if !retainedKeys[e.URLEnv] {
				delete(secrets, e.URLEnv)
			}
			if !retainedKeys[e.HeadersEnv] {
				delete(secrets, e.HeadersEnv)
			}
		}
	}
	cfg.Endpoints = endpoints
	p.saveCandidate(w, cfg, secrets, "Webhook配置无效或秘密存储名称冲突", "Webhook已保存并自动加载")
}

func validateEndpoint(cfg config.Config, e config.Endpoint, secrets map[string]string, required bool) error {
	rawURL := effective(secrets, e.URLEnv)
	rawHeaders := effective(secrets, e.HeadersEnv)
	if len(rawURL) > maxWebhookURLBytes || len(rawHeaders) > maxWebhookHeaderBytes {
		return errors.New("Webhook URL或请求头过长")
	}
	if rawURL == "" {
		if required {
			return errors.New("请先保存所选Webhook地址")
		}
		return nil
	}
	headers := map[string]string{}
	if rawHeaders != "" && json.Unmarshal([]byte(rawHeaders), &headers) != nil {
		return errors.New("Webhook请求头必须是JSON字符串映射")
	}
	if _, err := webhook.New(rawURL, headers, cfg.Webhook.Timeout, cfg.Webhook.AllowHTTP); err != nil {
		return errors.New("Webhook URL或请求头不安全，需要HTTPS")
	}
	return nil
}

func (p *Panel) webhooksForm() []WebhookForm {
	forms := []WebhookForm{}
	cfg := p.cfg
	for _, e := range cfg.Endpoints {
		forms = append(forms, WebhookForm{ID: e.ID, Name: e.Name, Configured: effective(p.secrets, e.URLEnv) != "", HeadersConfigured: effective(p.secrets, e.HeadersEnv) != ""})
	}
	return forms
}
