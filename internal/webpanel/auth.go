package webpanel

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"regexp"
)

const passwordRounds = 210000

// Auth stores only a salted PBKDF2 hash. Plaintext passwords are never persisted.
type Auth struct {
	Username string `json:"username"`
	Salt     string `json:"salt"`
	Hash     string `json:"hash"`
}

func randomToken() (string, error) {
	var b [32]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}
func MakeAuth(username, password string) (Auth, error) {
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`).MatchString(username) || len(password) < 16 || len(password) > 256 {
		return Auth{}, errors.New("用户名无效，密码需16至256字节")
	}
	salt, err := randomToken()
	if err != nil {
		return Auth{}, err
	}
	hash, err := pbkdf2.Key(sha256.New, password, []byte(salt), passwordRounds, 32)
	if err != nil {
		return Auth{}, err
	}
	return Auth{Username: username, Salt: salt, Hash: hex.EncodeToString(hash)}, nil
}
func (a Auth) valid() bool {
	salt, e1 := hex.DecodeString(a.Salt)
	hash, e2 := hex.DecodeString(a.Hash)
	return a.Username != "" && e1 == nil && e2 == nil && len(salt) == 32 && len(hash) == 32
}
func (a Auth) verify(username, password string) bool {
	if len(password) > 256 {
		return false
	}
	key, err := pbkdf2.Key(sha256.New, password, []byte(a.Salt), passwordRounds, 32)
	if err != nil {
		return false
	}
	expected, err := hex.DecodeString(a.Hash)
	if err != nil {
		return false
	}
	return subtle.ConstantTimeCompare(key, expected) == 1 && subtle.ConstantTimeCompare([]byte(username), []byte(a.Username)) == 1
}
