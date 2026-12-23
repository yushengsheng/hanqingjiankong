// Package telegram mirrors live market alerts to a single Telegram chat.
package telegram

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
)

// These keys cannot collide with valid environment variable names.
const (
	enabledKey = "telegram.enabled"
	syncKey    = "telegram.sync_all"
	tokenKey   = "telegram.bot_token"
	chatKey    = "telegram.chat_id"
)

type Settings struct {
	Enabled  bool   `json:"enabled"`
	SyncAll  bool   `json:"sync_all"`
	BotToken string `json:"-" yaml:"-"`
	ChatID   string `json:"-" yaml:"-"`
}

func (Settings) Format(f fmt.State, _ rune) { fmt.Fprint(f, "telegram.Settings(redacted)") }

func IsSecretKey(name string) bool {
	switch name {
	case enabledKey, syncKey, tokenKey, chatKey:
		return true
	}
	return false
}

func FromSecrets(values map[string]string) Settings {
	sync, exists := values[syncKey]
	return Settings{
		Enabled:  values[enabledKey] == "true",
		SyncAll:  !exists || sync == "true",
		BotToken: values[tokenKey],
		ChatID:   values[chatKey],
	}
}

// Store writes to the private state only. Clearing removes both credentials.
func (s Settings) Store(values map[string]string) {
	delete(values, tokenKey)
	delete(values, chatKey)
	if s == (Settings{SyncAll: true}) {
		delete(values, enabledKey)
		delete(values, syncKey)
		return
	}
	if s.BotToken != "" {
		values[tokenKey] = s.BotToken
	}
	if s.ChatID != "" {
		values[chatKey] = s.ChatID
	}
	values[enabledKey] = strconv.FormatBool(s.Enabled)
	values[syncKey] = strconv.FormatBool(s.SyncAll)
}

var tokenPattern = regexp.MustCompile(`^[1-9][0-9]{4,19}:[A-Za-z0-9_-]{30,80}$`)

func (s Settings) Validate() error {
	if !s.Enabled && s.BotToken == "" && s.ChatID == "" {
		return nil
	}
	if !tokenPattern.MatchString(s.BotToken) {
		return errors.New("invalid Telegram bot token")
	}
	id, err := strconv.ParseInt(s.ChatID, 10, 64)
	if err != nil || id == 0 || id <= -(1<<52) || id >= 1<<52 || strconv.FormatInt(id, 10) != s.ChatID {
		return errors.New("invalid Telegram chat ID")
	}
	return nil
}

func (s Settings) Configured() bool { return s.BotToken != "" && s.Validate() == nil }
func (s Settings) Active() bool     { return s.Enabled && s.SyncAll && s.Configured() }

// Route binds queued events to the original bot, token and recipient.
func (s Settings) Route() string {
	if !s.Active() {
		return ""
	}
	sum := sha256.Sum256([]byte(s.BotToken + "\x00" + s.ChatID))
	return hex.EncodeToString(sum[:])
}
