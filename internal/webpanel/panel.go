package webpanel

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/diagnostics"
)

type Options struct {
	Config    config.Config
	StatePath string
	Auth      Auth
	Secrets   map[string]string
	Apply     func(config.Config, map[string]string, func() error) error
	Status    func() any
	// Diagnostics receives the current successfully applied configuration, never startup state.
	Diagnostics  func(context.Context, config.Config) diagnostics.Snapshot
	StockSymbols func(string, int, int) any
	SpotSymbols  func(string, int, int) any

	// EquationEvents reads the separately collected event store; never fetches upstream.
	EquationEvents     func(context.Context, string, string, int) (any, error)
	TrustLoopbackProxy bool
}
type session struct {
	csrf    string
	expires time.Time
}
type rateEntry struct {
	count int
	until time.Time
}
type Panel struct {
	mu                   sync.Mutex
	opt                  Options
	sessions             map[[32]byte]session
	rates                map[string]rateEntry
	loginSlot            chan struct{}
	cfg                  config.Config
	secrets              map[string]string
	revision             string
	lastWebhookTest      *webhookTestResult
	webhookTests         map[string]webhookTestResult
	webhookTestOrder     []string
	webhookTestBusy      bool
	webhookTestUntil     time.Time
	binanceCatalogBusy   bool
	binanceCatalogLookup binanceCatalogLookupFunc
}

func New(opt Options) (*Panel, error) {
	if !opt.Auth.valid() || opt.StatePath == "" || opt.Apply == nil || opt.Status == nil {
		return nil, errors.New("面板初始化参数无效")
	}
	data, err := config.Marshal(opt.Config)
	if err != nil {
		return nil, err
	}
	p := &Panel{opt: opt, sessions: map[[32]byte]session{}, rates: map[string]rateEntry{}, loginSlot: make(chan struct{}, 1), cfg: opt.Config, secrets: cloneSecrets(opt.Secrets), binanceCatalogLookup: fetchBinanceCatalogCount}
	p.revision = revisionOf(data, p.secrets)
	return p, nil
}
func cloneSecrets(s map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range s {
		out[k] = v
	}
	return out
}
func revisionOf(data []byte, secrets map[string]string) string {
	b, _ := json.Marshal(secrets)
	h := sha256.New()
	h.Write(data)
	h.Write(b)
	return hex.EncodeToString(h.Sum(nil))[:24]
}
func reply(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		data = []byte(`{"error":"状态数据编码失败，请检查行情源"}`)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}
func reject(w http.ResponseWriter, status int, message string) {
	reply(w, status, map[string]string{"error": message})
}
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		return errors.New("需要 JSON 请求")
	}
	r.Body = http.MaxBytesReader(w, r.Body, 128<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return errors.New("请求格式无效或过大")
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return errors.New("请求只能包含一个 JSON 对象")
	}
	return nil
}
func sameOrigin(r *http.Request) bool {
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Scheme == "https" && u.Host == r.Host && u.Path == "" && u.User == nil
}
func (p *Panel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
	if r.TLS == nil {
		clientIP, ok := p.proxyClient(r)
		if !ok {
			reject(w, 400, "此面板需要HTTPS或已配置的本机HTTPS反向代理")
			return
		}
		r = r.Clone(r.Context())
		r.RemoteAddr = net.JoinHostPort(clientIP, "0")
	}
	if r.Method != "GET" && r.Method != "POST" {
		reject(w, 405, "不支持的请求方法")
		return
	}
	if !sameOrigin(r) {
		reject(w, 403, "拒绝跨站请求")
		return
	}
	if r.URL.Path == "/api/login" && r.Method == "POST" {
		p.login(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		p.mu.Lock()
		cookie, err := r.Cookie("__Host-market-session")
		var s session
		var key [32]byte
		if err == nil {
			key = sha256.Sum256([]byte(cookie.Value))
			s = p.sessions[key]
		}
		authed := err == nil && s.expires.After(time.Now())
		if !authed {
			delete(p.sessions, key)
		}
		if !authed {
			p.mu.Unlock()
			reject(w, 401, "请先登录")
			return
		}
		if r.Method == "POST" && subtle.ConstantTimeCompare([]byte(s.csrf), []byte(r.Header.Get("X-CSRF-Token"))) != 1 {
			p.mu.Unlock()
			reject(w, 403, "安全校验失败，请刷新后重试")
			return
		}
		switch {
		case r.URL.Path == "/api/session" && r.Method == "GET":
			p.mu.Unlock()
			reply(w, 200, map[string]string{"csrf": s.csrf})
			return
		case r.URL.Path == "/api/logout" && r.Method == "POST":
			delete(p.sessions, key)
			p.mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: "__Host-market-session", Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
			reply(w, 200, map[string]string{"message": "已退出"})
			return
		case r.URL.Path == "/api/settings" && r.Method == "GET":
			if _, err := config.Grouped(p.cfg); err != nil {
				p.mu.Unlock()
				reject(w, 422, "旧配置无法自动合并为统一策略：每个市场最多100个标的、10条策略，合计最多500个应用条件。请先备份并精简旧配置，或联系管理员协助迁移；原监控继续运行。")
				return
			}
			doc := p.publicSettings()
			p.mu.Unlock()
			reply(w, 200, doc)
			return
		case r.URL.Path == "/api/symbol-alerts" && r.Method == "POST":
			p.saveSymbolAlerts(w, r)
			p.mu.Unlock()
			return
		case r.URL.Path == "/api/webhooks" && r.Method == "POST":
			p.saveWebhooks(w, r)
			p.mu.Unlock()
			return
		case r.URL.Path == "/api/alert-templates" && r.Method == "POST":
			p.saveAlertTemplates(w, r)
			p.mu.Unlock()
			return
		case r.URL.Path == "/api/watchlist" && r.Method == "POST":
			p.saveWatchlist(w, r)
			p.mu.Unlock()
			return
		case r.URL.Path == "/api/extreme-settings" && r.Method == "POST":
			p.saveExtremeSettings(w, r)
			p.mu.Unlock()
			return
		case r.URL.Path == "/api/binance-stocks-catalog":
			p.mu.Unlock()
			p.binanceCatalog(w, r, key)
			return
		case r.URL.Path == "/api/equation-events":
			p.mu.Unlock()
			p.equationEvents(w, r)
			return
		case r.URL.Path == "/api/stock-extreme-symbols" && r.Method == "GET":
			p.mu.Unlock()
			p.stockExtremeSymbols(w, r)
			return
		case r.URL.Path == "/api/spot-extreme-symbols" && r.Method == "GET":
			p.mu.Unlock()
			readExtremeSymbols(w, r, "现货", p.opt.SpotSymbols)
			return
		case r.URL.Path == "/api/settings" && r.Method == "POST":
			p.save(w, r)
			p.mu.Unlock()
			return
		case r.URL.Path == "/api/webhook/test" && r.Method == "POST":
			p.manualWebhookTest(w, r)
			return
		case r.URL.Path == "/api/webhook/status" && r.Method == "GET":
			target := r.URL.Query().Get("webhook_id")
			if _, ok := p.webhookTestEndpoint(target); !ok {
				p.mu.Unlock()
				reject(w, 400, "请选择已保存的Webhook目标")
				return
			}
			doc := p.webhookStatus(target)
			p.mu.Unlock()
			reply(w, 200, doc)
			return
		case r.URL.Path == "/api/diagnostics" && r.Method == "GET":
			cfg := p.cfg
			callback := p.opt.Diagnostics
			p.mu.Unlock()
			if callback == nil {
				reject(w, http.StatusServiceUnavailable, "诊断暂不可用")
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			reply(w, 200, callback(ctx, cfg))
			return
		case r.URL.Path == "/api/status" && r.Method == "GET":
			p.mu.Unlock()
			replyStatus(w, r, p.opt.Status())
			return
		default:
			p.mu.Unlock()
			reject(w, 404, "接口不存在")
			return
		}
	}
	if r.Method != "GET" {
		reject(w, 404, "页面不存在")
		return
	}
	p.serveAsset(w, r)
}

// proxyClient accepts forwarded identity only from an explicitly enabled local
// proxy. Nginx must overwrite both headers, never append client supplied values.
func (p *Panel) proxyClient(r *http.Request) (string, bool) {
	if !p.opt.TrustLoopbackProxy || r.Header.Get("X-Forwarded-Proto") != "https" {
		return "", false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return "", false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return "", false
	}
	client := net.ParseIP(r.Header.Get("X-Real-IP"))
	if client == nil {
		return "", false
	}
	return client.String(), true
}

func (p *Panel) login(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decode(w, r, &body); err != nil {
		reject(w, 400, err.Error())
		return
	}
	ip, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		ip = r.RemoteAddr
	}
	now := time.Now()
	p.mu.Lock()
	for k, v := range p.rates {
		if !v.until.After(now) {
			delete(p.rates, k)
		}
	}
	entry, exists := p.rates[ip]
	if !exists {
		// Keep memory bounded without making unrelated clients share a lockout.
		// Evict the oldest failure window; retained clients keep their own limits.
		if len(p.rates) >= 1024 {
			var oldestIP string
			var oldest time.Time
			for k, v := range p.rates {
				if oldest.IsZero() || v.until.Before(oldest) {
					oldestIP, oldest = k, v.until
				}
			}
			delete(p.rates, oldestIP)
		}
		entry = rateEntry{until: now.Add(10 * time.Minute)}
	}
	if entry.count >= 8 {
		p.mu.Unlock()
		reject(w, 429, "登录尝试过多，请稍后再试")
		return
	}
	entry.count++
	p.rates[ip] = entry
	p.mu.Unlock()
	select {
	case p.loginSlot <- struct{}{}:
		defer func() { <-p.loginSlot }()
	default:
		reject(w, 429, "登录繁忙，请稍后重试")
		return
	}
	if !p.opt.Auth.verify(strings.TrimSpace(body.Username), body.Password) {
		reject(w, 401, "用户名或密码错误")
		return
	}
	token, err := randomToken()
	if err != nil {
		reject(w, 500, "无法创建会话")
		return
	}
	csrf, err := randomToken()
	if err != nil {
		reject(w, 500, "无法创建会话")
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for k, v := range p.sessions {
		if !v.expires.After(now) {
			delete(p.sessions, k)
		}
	}
	if len(p.sessions) >= 32 {
		for k := range p.sessions {
			delete(p.sessions, k)
			break
		}
	}
	p.sessions[sha256.Sum256([]byte(token))] = session{csrf: csrf, expires: now.Add(8 * time.Hour)}
	delete(p.rates, ip)
	http.SetCookie(w, &http.Cookie{Name: "__Host-market-session", Value: token, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 8 * 3600})
	reply(w, 200, map[string]string{"csrf": csrf})
}
