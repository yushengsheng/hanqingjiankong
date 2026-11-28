package webpanel

import (
	"marketwatch/internal/config"
	"testing"
)

func TestGroupedSavedStateAndSecretsSurviveRestart(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	doc := p.publicSettings()
	doc.Markets.Binance.Symbols = []string{"BTCUSDT", "ETHUSDT"}
	doc.WebhookURL = "https://example.invalid/hook?token=private-value"
	w := request(p, "POST", "/api/settings", string(mustJSON(doc)), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("save %d %s", w.Code, w.Body.String())
	}
	cfg, secrets, err := LoadManaged(p.opt.StatePath, p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Markets == nil || len(cfg.Rules) != 2 || secrets[cfg.Webhook.URLEnv] != doc.WebhookURL {
		t.Fatal("group or secret lost after reload")
	}
	rebuilt, err := config.Parse([]byte("rules:\n - id: ignored\n   market: binance\n   symbol: BTCUSDT\n   window: 1h\n   threshold_percent: 99\n   direction: up\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg2, secrets2, err := LoadManaged(p.opt.StatePath, rebuilt)
	if err != nil || cfg2.Rules[0].Threshold == 99 || secrets2[cfg.Webhook.URLEnv] != doc.WebhookURL {
		t.Fatal("restart ignored saved market config")
	}
}
