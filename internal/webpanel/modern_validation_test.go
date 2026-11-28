package webpanel

import (
	"net/http/httptest"
	"strings"
	"testing"

	"marketwatch/internal/config"
)

func TestModernUnusedLegacySecretIsNotASecondNotificationTarget(t *testing.T) {
	p, _ := setupPanel(t)
	cfg, err := config.UpgradeToSymbolAlerts(p.cfg)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Endpoints = []config.Endpoint{{ID: "only", Name: "唯一通知", URLEnv: "ONLY_URL", HeadersEnv: "ONLY_HEADERS"}}
	s := config.Strategy{ID: "mine", Window: 3600000000000, Threshold: 5, Direction: "both", Cooldown: 3600000000000, ResetRatio: .8, AnchorTolerance: 120000000000, MaxPriceAge: 120000000000}
	cfg, err = config.WithAlerts(cfg, []config.SymbolAlert{{Market: "binance", Symbol: "BTCUSDT", Strategies: []config.AlertStrategy{{Strategy: s, WebhookID: "only"}}}}, cfg.Endpoints)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DryRun = false
	secrets := map[string]string{"ONLY_URL": "https://example.invalid/route", cfg.Webhook.URLEnv: ""}
	w := httptest.NewRecorder()
	p.saveCandidate(w, cfg, secrets, "saved")
	if w.Code != 200 {
		t.Fatalf("named live endpoint incorrectly required legacy URL: %d %s", w.Code, w.Body.String())
	}
	cfg.DryRun = true
	secrets["ONLY_URL"] = "http://not-loopback.invalid/unsafe"
	w = httptest.NewRecorder()
	p.saveCandidate(w, cfg, secrets, "saved")
	if w.Code != 400 {
		t.Fatal("unsafe named endpoint bypassed save validation")
	}
	if strings.Contains(w.Body.String(), "not-loopback") {
		t.Fatal("validation leaked URL")
	}
}
