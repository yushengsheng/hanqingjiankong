package webpanel

import (
	"bytes"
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

	"marketwatch/internal/blackfriday"
	"marketwatch/internal/config"
	"marketwatch/internal/diagnostics"
	"marketwatch/internal/model"
	"marketwatch/internal/provider"
)

type Options struct {
	Config      config.Config
	StatePath   string
	Auth        Auth
	Secrets     map[string]string
	Apply       func(config.Config, map[string]string, func() error) error
	Status      func(context.Context) any
	BlackFriday func() *blackfriday.Snapshot
	StockChart  func(context.Context, config.Config, string, time.Time) ([]model.Quote, error)
	StockMarket func(context.Context, string, time.Time) (daily, intraday []provider.StockBar, session model.StockSession)
	// Diagnostics receives the current successfully applied configuration, never startup state.
	Diagnostics        func(context.Context, config.Config) diagnostics.Snapshot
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
	mu               sync.Mutex
	board            marketBoard
	meta             marketMetaCache
	offers           offerResponses
	opt              Options
	sessions         map[[32]byte]session
	rates            map[string]rateEntry
	loginSlot        chan struct{}
	cfg              config.Config
	secrets          map[string]string
	revision         string
	lastWebhookTest  *webhookTestResult
	webhookTests     map[string]webhookTestResult
	webhookTestOrder []string
	webhookTestBusy  bool
	webhookTestUntil time.Time
	telegramTest     telegramTest
}

func New(opt Options) (*Panel, error) {
	if !opt.Auth.valid() || opt.StatePath == "" || opt.Apply == nil || opt.Status == nil {
		return nil, errors.New("面板初始化参数无效")
	}
	cfg, data, err := config.PrepareSnapshot(opt.Config)
	if err != nil {
		return nil, err
	}
	p := &Panel{opt: opt, sessions: map[[32]byte]session{}, rates: map[string]rateEntry{}, loginSlot: make(chan struct{}, 1), cfg: cfg, secrets: cloneSecrets(opt.Secrets)}
	// Startup inputs are now owned by the live snapshot.
	p.opt.Config, p.opt.Secrets = config.Config{}, nil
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
		p.serveAPI(w, r)
		return
	}
	if r.Method != "GET" {
		reject(w, 404, "页面不存在")
		return
	}
	p.serveAsset(w, r)
}

func (p *Panel) serveAPI(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	cookie, err := r.Cookie("__Host-market-session")
	var s session
	var key [32]byte
	if err == nil {
		key = sha256.Sum256([]byte(cookie.Value))
		s = p.sessions[key]
	}
	if err != nil || !s.expires.After(time.Now()) {
		delete(p.sessions, key)
		p.mu.Unlock()
		reject(w, 401, "请先登录")
		return
	}
	if r.Method == http.MethodPost {
		if subtle.ConstantTimeCompare([]byte(s.csrf), []byte(r.Header.Get("X-CSRF-Token"))) != 1 {
			p.mu.Unlock()
			reject(w, 403, "安全校验失败，请刷新后重试")
			return
		}
		if r.URL.Path == "/api/logout" {
			delete(p.sessions, key)
			p.mu.Unlock()
			http.SetCookie(w, &http.Cookie{Name: "__Host-market-session", Value: "", Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
			reply(w, 200, map[string]string{"message": "已退出"})
			return
		}
		p.mu.Unlock()
		p.writeAPI(w, r, key, s)
		return
	}

	// Snapshot panel-owned state before encoding a response or starting I/O.
	var doc any
	switch r.URL.Path {
	case "/api/session":
		doc = map[string]string{"csrf": s.csrf}
	case "/api/settings":
		settings := p.publicSettings()
		p.mu.Unlock()
		settings.ExternalLinks = p.loadExternalLinks()
		reply(w, 200, settings)
		return
	case "/api/webhook/status":
		target := r.URL.Query().Get("webhook_id")
		if _, ok := p.webhookTestEndpoint(target); !ok {
			p.mu.Unlock()
			reject(w, 400, "请选择已保存的Webhook目标")
			return
		}
		doc = p.webhookStatus(target)
	default:
		cfg := p.cfg
		p.mu.Unlock()
		p.readAPI(w, r, cfg)
		return
	}
	p.mu.Unlock()
	reply(w, 200, doc)
}

func (p *Panel) readAPI(w http.ResponseWriter, r *http.Request, cfg config.Config) {
	base, timeout := cfg.Binance.BaseURL, cfg.RequestTimeout
	switch r.URL.Path {
	case "/api/black-friday":
		if p.opt.BlackFriday == nil {
			reject(w, http.StatusServiceUnavailable, "优惠数据暂不可用")
			return
		}
		p.offers.response(p.opt.BlackFriday())(w, r)
	case "/api/markets":
		p.markets(w, r, base, timeout)
	case "/api/market-history":
		p.marketHistory(w, r, base, timeout)
	case "/api/equity-history":
		p.equityHistory(w, r, cfg)
	case "/api/market-meta":
		p.marketMeta(w, r, base, timeout)
	case "/api/status":
		replyStatus(w, r, p.opt.Status(r.Context()))
	case "/api/diagnostics":
		callback := p.opt.Diagnostics
		if callback == nil {
			reject(w, http.StatusServiceUnavailable, "诊断暂不可用")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		reply(w, 200, callback(ctx, cfg))
	default:
		reject(w, 404, "接口不存在")
	}
}

// Read the bounded upload outside the panel lock. Check the session again
// before the handler validates and applies the change.
func (p *Panel) writeAPI(w http.ResponseWriter, r *http.Request, key [32]byte, authenticated session) {
	var write http.HandlerFunc
	switch r.URL.Path {
	case "/api/symbol-alerts":
		write = p.saveSymbolAlerts
	case "/api/alert-batch":
		write = p.saveAlertBatch
	case "/api/webhooks":
		write = p.saveWebhooks
	case "/api/telegram":
		write = p.saveTelegram
	case "/api/telegram/test":
		write = p.testTelegram
	case "/api/alert-templates":
		write = p.saveAlertTemplates
	case "/api/watchlist":
		write = p.saveWatchlist
	case "/api/external-links":
		write = p.saveExternalLinks
	case "/api/settings":
		write = p.save
	case "/api/webhook/test":
		write = p.manualWebhookTest
	default:
		reject(w, 404, "接口不存在")
		return
	}
	// Keep each handler's validation errors. Never decode a partial upload.
	var body []byte
	if isJSONRequest(r) {
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxJSONBodyBytes))
		if err == nil {
			body = data
		}
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.sessions[key] != authenticated || !authenticated.expires.After(time.Now()) {
		reject(w, 401, "请先登录")
		return
	}
	write(w, r)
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
	username := body.Username
	if username != p.opt.Auth.Username {
		username = strings.TrimSpace(username)
	}
	if !p.opt.Auth.verify(username, body.Password) {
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
