package webpanel

import (
	"fmt"
	"marketwatch/internal/model"
	"strings"
	"testing"
)

func TestLegacyMigrationLimitsReturnActionableErrorNotNullMarkets(t *testing.T) {
	p, _ := setupPanel(t)
	base := p.cfg.Rules[0]
	p.cfg.Rules = nil
	for i := 0; i < 11; i++ {
		r := base
		r.ID = fmt.Sprintf("legacy-%d", i)
		r.Threshold = float64(i + 1)
		p.cfg.Rules = append(p.cfg.Rules, r)
	}
	cookie, _ := login(t, p)
	w := request(p, "GET", "/api/settings", "", cookie, "")
	if w.Code != 422 {
		t.Fatalf("unmigratable legacy rules must be explicit failure, got%d %s", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), "旧配置") || !strings.Contains(w.Body.String(), "策略") {
		t.Fatalf("missing actionable migration error %s", w.Body.String())
	}
	if strings.Contains(w.Body.String(), `"markets":null`) {
		t.Fatal("returned successful-looking null markets")
	}
	// Existing runtime configuration must remain available for an operator to fix.
	if len(p.cfg.Rules) != 11 || p.cfg.Markets != nil {
		t.Fatal("failed migration mutated existing config")
	}
}

func TestLegacyMigrationCrossProductLimitsAreExplicit(t *testing.T) {
	p, _ := setupPanel(t)
	base := p.cfg.Rules[0]
	p.cfg.Rules = []model.Rule{}
	for i := 0; i < 51; i++ {
		for n := 0; n < 10; n++ {
			r := base
			r.ID = fmt.Sprintf("r%d-%d", i, n)
			r.Symbol = fmt.Sprintf("TOKEN%dUSDT", i)
			r.Threshold = float64(n + 1)
			p.cfg.Rules = append(p.cfg.Rules, r)
		}
	}
	cookie, _ := login(t, p)
	w := request(p, "GET", "/api/settings", "", cookie, "")
	if w.Code != 422 {
		t.Fatalf("oversized union responded%d", w.Code)
	}
}
