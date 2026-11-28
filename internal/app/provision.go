package app

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"time"

	"marketwatch/internal/webpanel"
)

// ProvisionSetup generates only a private one-time token; no auth or TLS files.
func ProvisionSetup(authPath, setupPath string) error {
	return webpanel.ProvisionSetup(authPath, setupPath)
}

// ProvisionWeb generates private auth files and a self-signed IP TLS certificate.
// It never overwrites an existing deployment or prints a password to logs.
func ProvisionWeb(authPath, certPath, keyPath, credentialsPath, ip string) error {
	address := net.ParseIP(ip)
	if address == nil {
		return errors.New("TLS证书需要有效IP")
	}
	for _, path := range []string{authPath, certPath, keyPath, credentialsPath} {
		if _, err := os.Lstat(path); err == nil || !errors.Is(err, os.ErrNotExist) {
			return errors.New("文件已存在，拒绝覆盖登录信息或证书")
		}
	}
	passwordBytes := make([]byte, 24)
	if _, err := rand.Read(passwordBytes); err != nil {
		return err
	}
	password := base64.RawURLEncoding.EncodeToString(passwordBytes)
	auth, err := webpanel.MakeAuth("admin", password)
	if err != nil {
		return err
	}
	authJSON, err := json.MarshalIndent(auth, "", "  ")
	if err != nil {
		return err
	}
	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return err
	}
	now := time.Now()
	tmpl := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Market Watch"}, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(1, 0, 0), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IPAddresses: []net.IP{address, net.ParseIP("127.0.0.1"), net.ParseIP("::1")}, DNSNames: []string{"localhost"}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &private.PublicKey, private)
	if err != nil {
		return err
	}
	pk, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		return err
	}
	creds, err := json.MarshalIndent(map[string]string{"username": "admin", "password": password}, "", "  ")
	if err != nil {
		return err
	}
	contents := []struct {
		path string
		data []byte
	}{{authPath, authJSON}, {certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}, {keyPath, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})}, {credentialsPath, creds}}
	for _, file := range contents {
		if err = os.MkdirAll(filepath.Dir(file.path), 0700); err != nil {
			return err
		}
		f, e := os.OpenFile(file.path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		if _, e = f.Write(file.data); e != nil {
			f.Close()
			return e
		}
		if e = f.Sync(); e != nil {
			f.Close()
			return e
		}
		if e = f.Close(); e != nil {
			return e
		}
	}
	return nil
}
