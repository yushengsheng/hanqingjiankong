package webpanel

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"regexp"
	"time"

	"marketwatch/internal/stockdirectory"
)

const binanceCatalogURL = "https://api.binance.com/sapi/v1/equity/market/exchangeInfo"

var binanceCatalogKeyPattern = regexp.MustCompile(`^[A-Za-z0-9]{64}$`)

// This client never sends the credential to a configurable host, environment
// proxy, or redirect. Its timeout covers both headers and the entire body.
var binanceCatalogClient = &http.Client{
	Transport:     &http.Transport{TLSHandshakeTimeout: 5 * time.Second, DisableKeepAlives: true},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	Timeout:       10 * time.Second,
}

type binanceCatalogLookupFunc func(context.Context, string) (int, error)

func fetchBinanceCatalogCount(ctx context.Context, key string) (int, error) {
	return readBinanceCatalogCount(ctx, binanceCatalogClient, binanceCatalogURL, key)
}

func readBinanceCatalogCount(ctx context.Context, client *http.Client, endpoint, key string) (int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return 0, errors.New("无法创建币安目录请求")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-MBX-APIKEY", key)
	res, err := client.Do(req)
	if err != nil {
		return 0, errors.New("无法连接币安股票目录，请稍后重试")
	}
	defer res.Body.Close()
	if res.StatusCode == 429 || res.StatusCode == 418 {
		return 0, errors.New("币安请求受限，请稍后重试")
	}
	if res.StatusCode == 451 {
		return 0, errors.New("币安限制该服务器所在地访问股票目录")
	}
	if res.StatusCode != http.StatusOK {
		var failure struct {
			Code int `json:"code"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 8192)).Decode(&failure)
		if res.StatusCode == 401 || res.StatusCode == 403 || failure.Code == -2014 || failure.Code == -2015 {
			return 0, errors.New("币安拒绝此 API Key，请检查读取权限和服务器出口 IP 白名单")
		}
		return 0, errors.New("币安股票目录请求失败，请稍后重试")
	}
	rows, err := stockdirectory.Parse(res.Body)
	if err != nil {
		return 0, errors.New("币安未返回可验证的完整股票目录")
	}
	return len(rows), nil
}

// This resource is owned only by the catalog settings, not by the monitor's
// active generation. Key changes do not reload providers or touch alert queues.
type binanceCatalogState struct {
	Revision    string    `json:"revision"`
	APIKey      string    `json:"api_key,omitempty"`
	SymbolCount int       `json:"symbol_count,omitempty"`
	CheckedAt   time.Time `json:"checked_at,omitempty"`
}

type binanceCatalogStatus struct {
	Revision      string     `json:"revision"`
	Configured    bool       `json:"configured"`
	SymbolCount   int        `json:"symbol_count,omitempty"`
	CheckedAt     *time.Time `json:"checked_at,omitempty"`
	APIKeyPreview string     `json:"api_key_preview,omitempty"`
}

func (s binanceCatalogState) status() binanceCatalogStatus {
	result := binanceCatalogStatus{Revision: s.Revision, Configured: s.APIKey != ""}
	if result.Configured {
		result.SymbolCount = s.SymbolCount
		result.CheckedAt = &s.CheckedAt
	}
	return result
}

func (p *Panel) binanceCatalogPath() string {
	return p.opt.StatePath + ".binance-stocks-catalog.json"
}

// BinanceCatalogCredential reads the scanner's credential from its atomic
// private resource, without taking the panel lock or exposing it to the API.
func (p *Panel) BinanceCatalogCredential() (key, revision string, err error) {
	s, err := loadBinanceCatalogState(p.binanceCatalogPath())
	return s.APIKey, s.Revision, err
}

func loadBinanceCatalogState(path string) (binanceCatalogState, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return binanceCatalogState{Revision: "unconfigured"}, nil
	}
	if err != nil {
		return binanceCatalogState{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		return binanceCatalogState{}, errors.New("invalid catalog state permissions")
	}
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(data) > 4096 {
		return binanceCatalogState{}, errors.New("invalid catalog state size")
	}
	var state binanceCatalogState
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&state); err != nil || d.Decode(new(any)) != io.EOF || state.Revision == "" ||
		(state.APIKey != "" && (!binanceCatalogKeyPattern.MatchString(state.APIKey) || state.SymbolCount <= 0 || state.CheckedAt.IsZero())) ||
		(state.APIKey == "" && (state.SymbolCount != 0 || !state.CheckedAt.IsZero())) {
		return binanceCatalogState{}, errors.New("invalid catalog state")
	}
	return state, nil
}

func (p *Panel) binanceCatalog(w http.ResponseWriter, r *http.Request, sessionKey [32]byte) {
	var revision, key string
	var clear bool
	if r.Method == http.MethodPost {
		var input map[string]json.RawMessage
		if err := decodeAlertInput(w, r, &input); err != nil {
			reject(w, 400, err.Error())
			return
		}
		for field, value := range input {
			var target any
			switch field {
			case "revision":
				target = &revision
			case "api_key":
				target = &key
			case "clear":
				target = &clear
			default:
				reject(w, 400, "请求包含不支持的配置字段")
				return
			}
			if json.Unmarshal(value, target) != nil {
				reject(w, 400, "配置字段格式无效")
				return
			}
		}
		if revision == "" || len(input) != 2 || (clear && key != "") || (!clear && !binanceCatalogKeyPattern.MatchString(key)) {
			reject(w, 400, "请输入完整的 64 位币安 API Key，或单独清除已保存的 Key")
			return
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.sessions[sessionKey].expires.After(time.Now()) {
		reject(w, 401, "登录已过期，请重新登录")
		return
	}
	path := p.binanceCatalogPath()
	current, err := loadBinanceCatalogState(path)
	if err != nil {
		reject(w, 500, "无法读取币安目录配置，请检查服务端状态")
		return
	}
	if r.Method == http.MethodGet {
		status := current.status()
		// The loader only accepts 64 ASCII alphanumeric characters for stored keys.
		// Readback is the only response that includes the preview.
		if status.Configured {
			status.APIKeyPreview = current.APIKey[:4] + "⋯" + current.APIKey[len(current.APIKey)-4:]
		}
		reply(w, 200, status)
		return
	}
	if revision != current.Revision {
		reject(w, 409, "目录配置已变更，请重新读取后再操作")
		return
	}
	if p.binanceCatalogBusy {
		reject(w, 429, "正在验证目录，请稍后重试")
		return
	}
	var count int
	if !clear {
		p.binanceCatalogBusy = true
		p.mu.Unlock()
		count, err = p.binanceCatalogLookup(r.Context(), key)
		p.mu.Lock()
		p.binanceCatalogBusy = false
		if !p.sessions[sessionKey].expires.After(time.Now()) {
			reject(w, 401, "登录已过期，请重新登录")
			return
		}
		if r.Context().Err() != nil {
			return
		}
		if err != nil || count <= 0 {
			text := "未能验证币安股票目录"
			if err != nil {
				text = err.Error()
			} // Lookup returns only fixed, sanitized messages.
			reject(w, http.StatusFailedDependency, text+"；原配置未变更")
			return
		}
	}
	if r.Context().Err() != nil {
		return
	}
	next, err := randomToken()
	if err != nil {
		reject(w, 500, "目录配置未保存")
		return
	}
	candidate := binanceCatalogState{Revision: next, APIKey: key, SymbolCount: count}
	if !clear {
		candidate.CheckedAt = time.Now().UTC()
	}
	payload, err := json.Marshal(candidate)
	if err != nil || atomicWrite(path, payload) != nil {
		reject(w, 500, "目录配置未保存")
		return
	}
	reply(w, 200, candidate.status())
}
