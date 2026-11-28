package webpanel

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// SetupToken is private installation state, never an API response.
type SetupToken struct {
	Version int    `json:"version"`
	Token   string `json:"token"`
}

// ProvisionSetup never creates credentials or TLS material and refuses existing state.
func ProvisionSetup(authPath, setupPath string) error {
	a, err := filepath.Abs(authPath)
	if err != nil || authPath == "" || setupPath == "" {
		return errors.New("初始化路径无效")
	}
	s, err := filepath.Abs(setupPath)
	if err != nil || a == s {
		return errors.New("初始化路径无效")
	}
	if _, err := os.Lstat(authPath); !errors.Is(err, os.ErrNotExist) {
		return errors.New("登录文件已存在或不可用，拒绝重新初始化")
	}
	if err := os.MkdirAll(filepath.Dir(authPath), 0700); err != nil {
		return errors.New("登录目录不可用")
	}
	token, err := randomToken()
	if err != nil {
		return errors.New("无法生成设置令牌")
	}
	data, err := json.Marshal(SetupToken{Version: 1, Token: token})
	if err != nil {
		return err
	}
	if err := publishPrivateExclusive(setupPath, data); err != nil {
		return errors.New("设置文件已存在或不可用，拒绝覆盖")
	}
	return nil
}

// publishPrivateExclusive publishes only a complete fsynced 0600 file. Link is
// atomic and fails for every existing destination (including symlinks), across
// independent processes. Never replace it with an exists-check plus Rename.
func publishPrivateExclusive(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".panel-private-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	defer f.Close()
	if err = f.Chmod(0600); err != nil {
		return err
	}
	if _, err = f.Write(data); err != nil {
		return err
	}
	if err = f.Sync(); err != nil {
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Link(f.Name(), path); err != nil {
		return err
	}
	// Publication is irreversible: directory-sync failure must not invite a reset.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

func validSetupToken(token string) bool {
	raw, err := hex.DecodeString(token)
	return err == nil && len(raw) == 32 && token == strings.ToLower(token)
}
