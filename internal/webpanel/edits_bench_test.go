package webpanel

import (
	"fmt"
	"testing"
	"time"

	"marketwatch/internal/config"
)

// The handler performs validation, snapshot encoding and revision calculation.
// Stub only Apply to exclude disk sync and network workers from the measurement.
func BenchmarkPanelEdit(b *testing.B) {
	for _, symbols := range []int{2, 80} {
		cfg, err := config.Parse([]byte("markets: {}\n"))
		if err != nil {
			b.Fatal(err)
		}
		ep := config.Endpoint{ID: "desk", Name: "Bench", URLEnv: "BENCH_NOTIFY", HeadersEnv: "BENCH_HEADERS"}
		var alerts []config.SymbolAlert
		for i := range symbols {
			symbol := fmt.Sprintf("S%03dUSDT", i)
			cfg.Markets.Binance.Symbols = append(cfg.Markets.Binance.Symbols, symbol)
			a := config.SymbolAlert{Market: "binance", Symbol: symbol}
			for j := range 5 {
				a.Strategies = append(a.Strategies, config.AlertStrategy{Strategy: config.Strategy{ID: fmt.Sprintf("s%d", j), Window: time.Hour, Threshold: float64(5 + j), Direction: "both", Cooldown: time.Hour, ResetRatio: 0.8, AnchorTolerance: time.Minute, MaxPriceAge: time.Minute}, WebhookID: ep.ID})
			}
			alerts = append(alerts, a)
		}
		cfg, err = config.WithAlerts(cfg, alerts, []config.Endpoint{ep})
		if err != nil {
			b.Fatal(err)
		}
		doc, err := config.Marshal(cfg)
		if err != nil {
			b.Fatal(err)
		}
		b.Run(fmt.Sprintf("%d-conditions", len(cfg.Rules)), func(b *testing.B) {
			b.Run("parse", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := config.Parse(doc); err != nil {
						b.Fatal(err)
					}
				}
			})
			panel := func() *Panel {
				return &Panel{cfg: cfg, revision: "bench", secrets: map[string]string{ep.URLEnv: "https://example.invalid/test", ep.HeadersEnv: ""}, opt: Options{Apply: func(config.Config, map[string]string, func() error) error { return nil }}}
			}
			b.Run("one-alert", func(b *testing.B) {
				p := panel()
				a := p.symbolAlertsForm()[0]
				a.Strategies[0].Threshold = 42
				body := string(mustJSON(struct {
					SymbolAlertForm
					Revision string `json:"revision"`
				}{a, "bench"}))
				b.ReportAllocs()
				for b.Loop() {
					p.cfg, p.revision = cfg, "bench"
					w := directAlertAPI(p, p.saveSymbolAlerts, body)
					if w.Code != 200 || len(p.cfg.Rules) != len(cfg.Rules) {
						b.Fatalf("alert edit failed (%d)", w.Code)
					}
				}
			})
			b.Run("settings", func(b *testing.B) {
				p := panel()
				body := string(mustJSON(map[string]any{"revision": "bench", "dry_run": true, "poll_interval": "45s", "markets": p.publicSettings().Markets}))
				b.ReportAllocs()
				for b.Loop() {
					p.cfg, p.revision = cfg, "bench"
					w := directAlertAPI(p, p.save, body)
					if w.Code != 200 || p.cfg.PollInterval != 45*time.Second {
						b.Fatalf("settings edit failed (%d)", w.Code)
					}
				}
			})
		})
	}
}
