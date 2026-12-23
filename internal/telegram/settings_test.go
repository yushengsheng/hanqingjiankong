package telegram

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"testing"
)

func sampleSettings() Settings {
	return Settings{
		Enabled: true, SyncAll: true,
		BotToken: strings.Repeat("1", 5) + ":" + strings.Repeat("a", 32),
		ChatID:   strconv.Itoa(42),
	}
}

func TestPrivateSettings(t *testing.T) {
	empty := FromSecrets(nil)
	if empty.Enabled || !empty.SyncAll || empty.Active() || empty.Configured() || empty.Route() != "" || empty.Validate() != nil {
		t.Fatal("unconfigured Telegram should be inactive")
	}
	values := map[string]string{"keep": "unchanged"}
	s := sampleSettings()
	s.Store(values)
	if FromSecrets(values) != s || len(values) != 5 || !s.Configured() || !s.Active() || len(s.Route()) != 64 {
		t.Fatal("settings did not survive storage")
	}
	for k := range values {
		if IsSecretKey(k) != (k != "keep") || IsSecretKey(k+".extra") {
			t.Fatal("reserved keys must match exactly")
		}
	}
	for _, change := range []func(*Settings){
		func(v *Settings) { v.ChatID = "-" + v.ChatID },
		func(v *Settings) { v.BotToken += "x" },
		func(v *Settings) { v.Enabled = false },
		func(v *Settings) { v.SyncAll = false },
	} {
		updated := s
		change(&updated)
		updated.Store(values)
		if !updated.Configured() || updated.Route() == s.Route() || FromSecrets(values) != updated || updated.Active() != (updated.Route() != "") {
			t.Fatal("route must change or disappear when its recipient, token or delivery policy changes")
		}
	}
	empty.Store(values)
	if FromSecrets(values) != empty || values["keep"] != "unchanged" || len(values) != 1 {
		t.Fatal("credential removal failed")
	}
}

func TestRejectInvalidCredentials(t *testing.T) {
	for _, value := range []string{"", "0", "01", "+1", "-0", " 1", "@unsupported", strconv.FormatInt(1<<52, 10), strconv.FormatInt(-(1 << 52), 10)} {
		s := sampleSettings()
		s.ChatID = value
		if s.Validate() == nil || s.Configured() || s.Active() {
			t.Fatal("invalid chat identifier accepted")
		}
	}
	for _, value := range []string{"", "invalid", sampleSettings().BotToken + "/path", sampleSettings().BotToken + "\n"} {
		s := sampleSettings()
		s.BotToken = value
		if s.Validate() == nil || s.Configured() || s.Active() {
			t.Fatal("invalid token accepted")
		}
	}
}

func TestCredentialsNotExposed(t *testing.T) {
	s := sampleSettings()
	for _, item := range []any{s, &s, New(s)} {
		raw, err := json.Marshal(item)
		if err != nil {
			t.Fatal("marshal failed")
		}
		output := string(raw) + fmt.Sprintf("%v %+v %#v", item, item, item)
		if strings.Contains(output, s.BotToken) || strings.Contains(output, s.ChatID) {
			t.Fatal("credential exposed")
		}
	}
}
