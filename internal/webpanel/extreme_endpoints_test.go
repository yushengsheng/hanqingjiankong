package webpanel

import (
	"encoding/json"
	"testing"
)

func TestSaveExtremeSettings(t *testing.T) {
	p := setupSymbolPanel(t)
	cookie, csrf := login(t, p)

	// 1. Invalid revision
	w := request(p, "POST", "/api/extreme-settings", `{"revision":"wrong","threshold_5m":10,"threshold_1h":20,"threshold_4h":30,"threshold_24h":50}`, cookie, csrf)
	if w.Code != 409 {
		t.Fatalf("expected 409 for wrong revision, got %d: %s", w.Code, w.Body.String())
	}

	// 2. Invalid threshold (0)
	w = request(p, "POST", "/api/extreme-settings", string(mustJSON(map[string]any{
		"revision":      p.revision,
		"threshold_5m":  0,
		"threshold_1h":  20,
		"threshold_4h":  30,
		"threshold_24h": 50,
	})), cookie, csrf)
	if w.Code != 400 {
		t.Fatalf("expected 400 for threshold_5m=0, got %d", w.Code)
	}

	// 3. Valid settings save
	w = request(p, "POST", "/api/extreme-settings", string(mustJSON(map[string]any{
		"revision":      p.revision,
		"enabled":       true,
		"threshold_5m":  12.5,
		"threshold_1h":  25.0,
		"threshold_4h":  35.0,
		"threshold_24h": 55.0,
		"webhook_id":    "",
	})), cookie, csrf)
	if w.Code != 200 {
		t.Fatalf("expected 200 for valid extreme settings, got %d: %s", w.Code, w.Body.String())
	}

	var res map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil || res["revision"] == "" {
		t.Fatalf("expected revision in response: %v", res)
	}

	// 4. Verify publicSettings readback
	pub := p.publicSettings()
	if pub.Extreme == nil {
		t.Fatal("expected non-nil Extreme in public settings")
	}
	if pub.Extreme.Threshold5m != 12.5 || pub.Extreme.Threshold1h != 25.0 || pub.Extreme.Threshold4h != 35.0 || pub.Extreme.Threshold24h != 55.0 {
		t.Fatalf("unexpected extreme settings values: %+v", pub.Extreme)
	}
}
