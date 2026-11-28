package runtime

import (
	"context"
	"errors"
	"reflect"

	"strings"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/extreme"
	"marketwatch/internal/model"
	"marketwatch/internal/stockradar"
	"marketwatch/internal/store"
)

func scannerConfig(cfg config.Config) extreme.Config {
	e := config.DefaultExtremeConfig()
	if cfg.Extreme != nil {
		e = *cfg.Extreme
	}
	return extreme.Config{Enabled: e.Enabled, NotifyWechat: e.NotifyWechat, Threshold5m: e.Threshold5m, Threshold1h: e.Threshold1h, Threshold4h: e.Threshold4h, Threshold24h: e.Threshold24h, Cooldown: e.Cooldown}
}
func sameOrdinaryConfig(a, b config.Config) bool {
	a.Extreme = nil
	b.Extreme = nil
	a.StockExtreme = nil
	b.StockExtreme = nil
	a.Templates = nil
	b.Templates = nil
	return reflect.DeepEqual(a, b)
}
func cloneValues(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
func extremePolicyEqual(a, b config.Config) bool {
	return reflect.DeepEqual(scannerConfig(a), scannerConfig(b))
}

// extremeEvent matches the scanner's complete identity, not the user-controlled
// rule prefix. Ordinary rules may legitimately use extreme-* IDs.
func extremeEvent(e model.Event) bool {
	switch e.Market {
	case stockradar.Market:
		return stockradar.IsAlert(e)
	case "binance", "binance_futures":
		if len(e.Symbol) <= 4 || len(e.Symbol) > 40 || !strings.HasSuffix(e.Symbol, "USDT") {
			return false
		}
		for _, c := range e.Symbol {
			if !(c >= 'A' && c <= 'Z') && !(c >= '0' && c <= '9') {
				return false
			}
		}
	default:
		return false
	}
	d, err := time.ParseDuration(e.Window)
	if err != nil {
		return false
	}
	w := map[time.Duration]string{5 * time.Minute: "5m", time.Hour: "1h", 4 * time.Hour: "4h", 24 * time.Hour: "24h"}[d]
	return w != "" && e.RuleID == "extreme-"+e.Market+"-"+e.Symbol+"-"+w
}

func invalidatedBy(old, next config.Config, oldSecrets, newSecrets map[string]string) func(model.Event) bool {
	changedTargets := map[string]bool{}
	defaultTargetChanged := old.Alerts == nil && (old.Webhook != next.Webhook || oldSecrets[old.Webhook.URLEnv] != newSecrets[next.Webhook.URLEnv] || oldSecrets[old.Webhook.HeadersEnv] != newSecrets[next.Webhook.HeadersEnv])
	if old.Alerts != nil && (!reflect.DeepEqual(oldSecrets, newSecrets) || !reflect.DeepEqual(old.Endpoints, next.Endpoints) || old.Webhook != next.Webhook) {
		// Endpoint changes invalidate only snapshots routed to a changed endpoint.
		for _, ep := range old.Endpoints {
			same := false
			for _, n := range next.Endpoints {
				if n.ID == ep.ID && n.URLEnv == ep.URLEnv && n.HeadersEnv == ep.HeadersEnv && oldSecrets[ep.URLEnv] == newSecrets[n.URLEnv] && oldSecrets[ep.HeadersEnv] == newSecrets[n.HeadersEnv] {
					same = true
					break
				}
			}
			if !same {
				changedTargets[ep.ID] = true
			}
		}
	}
	rules := map[string]model.Rule{}
	for _, r := range next.Rules {
		rules[r.ID] = r
	}
	oldRules := map[string]model.Rule{}
	for _, r := range old.Rules {
		oldRules[r.ID] = r
	}
	return func(e model.Event) bool {
		if next.DryRun || old.Database != next.Database {
			return true
		}
		// Legacy rules can reuse the ID, but cannot emit this cash-price market/feed
		// identity. Only crypto scanner events still need ordinary-rule priority.
		if stockradar.IsAlert(e) {
			return config.StockExtremeConfig(old) != config.StockExtremeConfig(next)
		}
		before, had := oldRules[e.RuleID]
		after, exists := rules[e.RuleID]
		if !had && !exists && extremeEvent(e) {
			return !extremePolicyEqual(old, next)
		}
		if !had || !exists || before != after || defaultTargetChanged || changedTargets[e.WebhookID] {
			return true
		}
		if e.Market == "binance" && old.Binance.BaseURL != next.Binance.BaseURL {
			return true
		}
		if e.Market == "alpaca" && (old.EquitySource != next.EquitySource || old.Alpaca != next.Alpaca || old.Binance.StocksWSURL != next.Binance.StocksWSURL || old.Binance.FuturesURL != next.Binance.FuturesURL) {
			return true
		}
		return false
	}
}
func restoreScanner(s *extreme.Scanner, db *store.Store, cfg config.Config) error {
	e := scannerConfig(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, err := db.EventsSince(ctx, time.Now().Add(-e.Cooldown))
	if err != nil {
		return errors.New("extreme cooldown restore failed")
	}
	// Fresh scanner instances isolate live/dry and different databases.
	s.RestoreCooldowns(events)
	return nil
}
