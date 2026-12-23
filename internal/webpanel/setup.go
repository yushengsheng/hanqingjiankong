package webpanel

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"sync"
	"syscall"
	"unicode/utf8"
)

// SetupOptions keeps setup in front of the real panel. Factory uses the same
// runtime callbacks as an existing deployment; it is never called without auth.
type SetupOptions struct {
	AuthPath, SetupPath string
	TrustLoopbackProxy  bool
	Factory             func(Auth) (http.Handler, error)
}
type SetupRouter struct {
	mu      sync.Mutex
	opt     SetupOptions
	handler http.Handler
}

func readPanelAuth(path string) (Auth, bool, error) {
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return Auth{}, false, nil
	} else if err != nil {
		return Auth{}, true, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Auth{}, true, err
	}
	var auth Auth
	if err = json.Unmarshal(data, &auth); err != nil {
		return Auth{}, true, err
	}
	if !auth.valid() {
		return Auth{}, true, errors.New("登录文件无效")
	}
	return auth, true, nil
}
func readSetupToken(path string) (SetupToken, error) {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return SetupToken{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return SetupToken{}, err
	}
	if !st.Mode().IsRegular() || st.Mode().Perm() != 0600 || st.Size() > 4096 {
		return SetupToken{}, errors.New("设置文件必须是权限600的私有普通文件")
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil {
		return SetupToken{}, err
	}
	if len(data) > 4096 {
		return SetupToken{}, errors.New("设置文件过大")
	}
	if err = exactSetupObject(data, map[string]bool{"version": false, "token": true}); err != nil {
		return SetupToken{}, err
	}
	var token SetupToken
	if err = json.Unmarshal(data, &token); err != nil {
		return token, err
	}
	if token.Version != 1 || !validSetupToken(token.Token) {
		return token, errors.New("设置文件无效")
	}
	return token, nil
}
func NewSetupRouter(opt SetupOptions) (*SetupRouter, error) {
	if opt.AuthPath == "" || opt.SetupPath == "" || opt.Factory == nil {
		return nil, errors.New("设置参数无效")
	}
	s := &SetupRouter{opt: opt}
	auth, exists, err := readPanelAuth(opt.AuthPath)
	if err != nil {
		return nil, err
	}
	if exists {
		s.handler, err = opt.Factory(auth)
		if err == nil && s.handler == nil {
			err = errors.New("面板工厂未返回处理器")
		}
	} else {
		_, err = readSetupToken(opt.SetupPath)
	}
	if err != nil {
		return nil, err
	}
	return s, nil
}
func setupHeaders(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
}
func (s *SetupRouter) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setupHeaders(w)
	if r.TLS == nil {
		proxy := Panel{opt: Options{TrustLoopbackProxy: s.opt.TrustLoopbackProxy}}
		if _, ok := proxy.proxyClient(r); !ok {
			reject(w, 400, "此面板需要HTTPS或已配置的本机HTTPS反向代理")
			return
		}
	}
	if !sameOrigin(r) {
		reject(w, 403, "拒绝跨站请求")
		return
	}
	if r.Method == "GET" && r.URL.Path == logoPath {
		serveLogo(w)
		return
	}
	if r.Method == "GET" && (r.URL.Path == "/setup.js" || r.URL.Path == "/setup.css") {
		serveSetupAsset(w, r)
		return
	}
	s.mu.Lock()
	var auth Auth
	var exists bool
	var err error
	if s.handler != nil {
		exists = true
	} else {
		auth, exists, err = readPanelAuth(s.opt.AuthPath)
	}
	if err != nil {
		s.mu.Unlock()
		reject(w, 503, "登录文件不可用，设置已锁定")
		return
	}
	if exists {
		if r.URL.Path == "/api/setup" {
			s.mu.Unlock()
			if r.Method == "GET" {
				reply(w, 200, map[string]bool{"enabled": false})
			} else {
				reject(w, 409, "已经设置，请登录")
			}
			return
		}
		if s.handler == nil {
			var candidate http.Handler
			candidate, err = s.opt.Factory(auth)
			if err == nil {
				s.handler = candidate
			}
		}
		handler := s.handler
		s.mu.Unlock()
		if err != nil || handler == nil {
			reject(w, 503, "面板暂不可用")
			return
		}
		handler.ServeHTTP(w, r)
		return
	}
	defer s.mu.Unlock()
	if r.URL.Path != "/api/setup" {
		if r.Method == "GET" && serveSetupAsset(w, r) {
			return
		}
		reject(w, 503, "请先完成账户设置")
		return
	}
	if r.Method == "GET" {
		reply(w, 200, map[string]bool{"enabled": true})
		return
	}
	if r.Method != "POST" {
		reject(w, 405, "不支持的请求方法")
		return
	}
	token, err := readSetupToken(s.opt.SetupPath)
	if err != nil {
		// Another router may have published the account and retired the link
		// between our initial check and this read.
		if _, ready, checkErr := readPanelAuth(s.opt.AuthPath); checkErr == nil && ready {
			reject(w, 409, "已经设置，请登录")
			return
		}
	}
	if err != nil || subtle.ConstantTimeCompare([]byte(token.Token), []byte(r.Header.Get("X-Market-Setup-Token"))) != 1 {
		reject(w, 403, "一次性设置链接无效")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Confirm  string `json:"password_confirm"`
	}
	if err := decodeSetup(w, r, &body); err != nil || body.Password != body.Confirm {
		reject(w, 400, "设置输入无效")
		return
	}
	auth, err = MakeAuth(body.Username, body.Password)
	if err != nil {
		reject(w, 400, "用户名和密码不能为空，且两次密码须一致")
		return
	}
	data, err := json.Marshal(auth)
	if err != nil {
		reject(w, 500, "无法保存账户")
		return
	}
	if err = publishPrivateExclusive(s.opt.AuthPath, data); err != nil {
		if errors.Is(err, os.ErrExist) {
			reject(w, 409, "已经设置，请登录")
		} else {
			reject(w, 500, "无法保存账户")
		}
		return
	}
	_ = os.Remove(s.opt.SetupPath) // Auth publication, not deletion, is the one-time boundary.
	reply(w, 201, map[string]bool{"setup_complete": true})
}

// Decode exact keys and string values before typed decoding: encoding/json by
// itself silently accepts duplicate keys, case variants and null strings.
func decodeSetup(w http.ResponseWriter, r *http.Request, dst any) error {
	if r.Header.Get("Content-Type") != "application/json" && r.Header.Get("Content-Type") != "application/json; charset=utf-8" {
		return errors.New("需要JSON请求")
	}
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
	if err != nil {
		return err
	}
	if err = exactSetupObject(data, map[string]bool{"username": true, "password": true, "password_confirm": true}); err != nil {
		return err
	}
	return json.Unmarshal(data, dst)
}
func exactSetupObject(data []byte, fields map[string]bool) error {
	if !utf8.Valid(data) {
		return errors.New("需要UTF-8")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return errors.New("需要对象")
	}
	seen := map[string]bool{}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return err
		}
		name, ok := key.(string)
		isString, allowed := fields[name]
		if !ok || seen[name] || !allowed {
			return errors.New("字段无效")
		}
		seen[name] = true
		value, err := d.Token()
		if err != nil {
			return err
		}
		if isString {
			if _, ok := value.(string); !ok {
				return errors.New("需要字符串")
			}
		} else {
			if value != json.Number("1") {
				return errors.New("版本无效")
			}
		}
	}
	if _, err = d.Token(); err != nil {
		return err
	}
	if len(seen) != len(fields) {
		return errors.New("字段缺失")
	}
	if _, err = d.Token(); err != io.EOF {
		return errors.New("尾随内容")
	}
	return nil
}
