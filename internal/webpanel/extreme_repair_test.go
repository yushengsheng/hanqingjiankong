package webpanel

import (
	"encoding/json"
	"math"
	"net/http/httptest"
	"testing"
)

func TestRepairExtremeOmittedFlagsPreserveMute(t *testing.T) {
	p := setupSymbolPanel(t)
	p.cfg.Extreme.NotifyWechat = false
	p.cfg.Extreme.Enabled = true
	cookie, csrf := login(t, p)
	w := request(p, "POST", "/api/extreme-settings", string(mustJSON(map[string]any{"revision": p.revision, "threshold_5m": 20, "threshold_1h": 25, "threshold_4h": 50, "threshold_24h": 80})), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("save: %d", w.Code)
	}
	if p.publicSettings().Extreme.NotifyWechat {
		t.Fatal("omitted notify flag unmuted")
	}
}
func TestRepairReplyNonfiniteReturnsErrorNotEmptySuccess(t *testing.T) {
	w := httptest.NewRecorder()
	reply(w, 200, map[string]float64{"bad": math.NaN()})
	if w.Code != 500 || !json.Valid(w.Body.Bytes()) {
		t.Fatalf("nonfinite got status%d body=%q", w.Code, w.Body.String())
	}
}
