package webpanel

import (
	"os"
	"testing"

	"marketwatch/internal/config"
)

func TestProductionPanelStateCompatibility(t *testing.T) {
	path := os.Getenv("MW_TEST_PANEL_STATE_PATH")
	if path == "" {
		t.Skip("no production panel-state.json present")
	}
	liveCfg, _, err := LoadManaged(path, config.Config{})
	if err != nil {
		t.Fatalf("production panel-state.json fails to load: %v", err)
	}
	if liveCfg.DryRun {
		t.Errorf("production panel-state.json has dry_run=true, expected false")
	}
	if liveCfg.EquitySource != "binance_stocks" {
		t.Errorf("production panel-state.json has equity_source=%q, expected binance_stocks", liveCfg.EquitySource)
	}
}

func TestAlertTemplatesLifecycle(t *testing.T) {
	p := setupSymbolPanel(t)
	hooks := []any{map[string]any{"id": "hook1", "name": "Hook 1", "url": "https://example.invalid/private"}}
	w := directAlertAPI(p, p.saveWebhooks, string(mustJSON(map[string]any{"revision": p.revision, "webhooks": hooks})))
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}

	// 1. Initial public settings has empty templates
	settings := p.publicSettings()
	if len(settings.Templates) != 0 {
		t.Fatalf("expected empty templates, got %d", len(settings.Templates))
	}

	// 2. Save new template
	templatePayload := map[string]any{
		"revision": p.revision,
		"templates": []any{
			map[string]any{
				"id":   "tpl_aggressive",
				"name": "激进波动监控",
				"strategies": []any{
					map[string]any{
						"id":                "s1",
						"window":            "1d",
						"direction":         "both",
						"threshold_percent": 3.0,
						"cooldown":          "1h",
						"reset_ratio":       0.8,
						"anchor_tolerance":  "2m",
						"max_price_age":     "2m",
						"webhook_id":        "hook1",
					},
				},
			},
		},
	}
	w = directAlertAPI(p, p.saveAlertTemplates, string(mustJSON(templatePayload)))
	if w.Code != 200 {
		t.Fatalf("save templates failed: %d %s", w.Code, w.Body.String())
	}

	// 3. Read back from publicSettings
	settings = p.publicSettings()
	if len(settings.Templates) != 1 {
		t.Fatalf("expected 1 template, got %d", len(settings.Templates))
	}
	if settings.Templates[0].ID != "tpl_aggressive" || settings.Templates[0].Name != "激进波动监控" {
		t.Fatalf("template content mismatch: %+v", settings.Templates[0])
	}
	if len(settings.Templates[0].Strategies) != 1 || settings.Templates[0].Strategies[0].Threshold != 3.0 {
		t.Fatalf("template strategies mismatch: %+v", settings.Templates[0].Strategies)
	}

	// 4. Stale revision rejects 409
	w = directAlertAPI(p, p.saveAlertTemplates, string(mustJSON(map[string]any{"revision": "stale-revision", "templates": []any{}})))
	if w.Code != 409 {
		t.Fatalf("expected 409 on stale revision, got %d", w.Code)
	}

	// 5. Invalid template name or unknown webhook rejects 400
	badPayload := map[string]any{
		"revision": p.revision,
		"templates": []any{
			map[string]any{
				"id":   "tpl_bad",
				"name": "",
				"strategies": []any{
					map[string]any{
						"id":                "s1",
						"window":            "1h",
						"direction":         "up",
						"threshold_percent": 5.0,
						"cooldown":          "1h",
						"reset_ratio":       0.8,
						"anchor_tolerance":  "2m",
						"max_price_age":     "2m",
						"webhook_id":        "nonexistent",
					},
				},
			},
		},
	}
	w = directAlertAPI(p, p.saveAlertTemplates, string(mustJSON(badPayload)))
	if w.Code != 400 {
		t.Fatalf("expected 400 on bad template, got %d", w.Code)
	}
}
