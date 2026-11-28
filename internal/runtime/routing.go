package runtime

import (
	"context"
	"encoding/json"
	"errors"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/monitor"
	"marketwatch/internal/webhook"
)

// namedRouter is an immutable snapshot of destination senders for one generation.
// Events carry their own destination; neither rules nor secrets are re-read.
type namedRouter struct {
	senders map[string]webhook.Sender
}

func (r *namedRouter) Send(ctx context.Context, event model.Event) error {
	sender, exists := r.senders[event.WebhookID]
	if !exists || event.WebhookID == "" {
		return errors.New("named webhook target unavailable")
	}
	return sender.Send(ctx, event)
}

// PrepareNamedSender constructs senders without making network requests.
// The controller calls this only for a live, modern configuration.
func PrepareNamedSender(cfg config.Config, lookup func(string) string) (monitor.Sender, error) {
	used := make(map[string]bool)
	if cfg.Alerts != nil {
		for _, alert := range *cfg.Alerts {
			for _, strategy := range alert.Strategies {
				if strategy.WebhookID == "" {
					return nil, errors.New("named webhook target unavailable")
				}
				used[strategy.WebhookID] = true
			}
		}
	}
	if len(used) == 0 {
		return nil, nil
	}
	router := &namedRouter{senders: make(map[string]webhook.Sender)}
	seen := make(map[string]bool)
	for _, endpoint := range cfg.Endpoints {
		if endpoint.ID == "" || seen[endpoint.ID] {
			return nil, errors.New("invalid named webhook destinations")
		}
		seen[endpoint.ID] = true
		rawURL := lookup(endpoint.URLEnv)
		if rawURL == "" && !used[endpoint.ID] {
			continue
		}
		headers := map[string]string{}
		if raw := lookup(endpoint.HeadersEnv); raw != "" {
			if json.Unmarshal([]byte(raw), &headers) != nil {
				return nil, errors.New("invalid named webhook headers")
			}
		}
		sender, err := webhook.New(rawURL, headers, cfg.Webhook.Timeout, cfg.Webhook.AllowHTTP)
		if err != nil {
			return nil, errors.New("invalid named webhook configuration")
		}
		router.senders[endpoint.ID] = sender
	}
	for target := range used {
		if _, exists := router.senders[target]; !exists {
			return nil, errors.New("named webhook target unavailable")
		}
	}
	return router, nil
}
