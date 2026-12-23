package runtime

import (
	"reflect"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
)

func sameRuntimeConfig(a, b config.Config) bool {
	a.Templates = nil
	b.Templates = nil
	a.DefaultWebhookID = ""
	b.DefaultWebhookID = ""
	return reflect.DeepEqual(a, b)
}

func cloneValues(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

func invalidatedBy(old, next config.Config, oldSecrets, newSecrets map[string]string) func(model.Event) bool {
	changedTargets := map[string]bool{}
	for _, ep := range old.Endpoints {
		changedTargets[ep.ID] = true
		for _, n := range next.Endpoints {
			if n.ID == ep.ID && n.URLEnv == ep.URLEnv && n.HeadersEnv == ep.HeadersEnv && oldSecrets[ep.URLEnv] == newSecrets[n.URLEnv] && oldSecrets[ep.HeadersEnv] == newSecrets[n.HeadersEnv] {
				delete(changedTargets, ep.ID)
				break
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
		before, had := oldRules[e.RuleID]
		after, exists := rules[e.RuleID]
		if !had || !exists || before != after || changedTargets[e.WebhookID] {
			return true
		}
		if e.Market == "binance" && old.Binance.BaseURL != next.Binance.BaseURL {
			return true
		}
		if e.Market == "alpaca" && (old.EquitySource != next.EquitySource || old.Binance.StocksWSURL != next.Binance.StocksWSURL || old.Binance.FuturesURL != next.Binance.FuturesURL) {
			return true
		}
		return false
	}
}
