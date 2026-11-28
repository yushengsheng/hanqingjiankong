package webpanel

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

const statusViewHeader = "X-Market-Watch-View"

// replyStatus is deliberately opt-in, not middleware: session/configuration,
// diagnostics, writes and every error response must remain uncompressed. Status
// is a detached market-data view without secrets or request-controlled echoes.
func replyStatus(w http.ResponseWriter, r *http.Request, value any) {
	addVary(w.Header(), statusViewHeader)
	addVary(w.Header(), "Accept-Encoding")
	data, err := json.Marshal(value)
	if err == nil {
		views := r.Header.Values(statusViewHeader)
		if len(views) == 1 && views[0] == "panel" {
			data, err = projectPanelStatus(data)
		}
	}
	if err != nil {
		reject(w, http.StatusInternalServerError, "状态数据编码失败，请检查行情源")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	writeCompressibleBody(w, r, append(data, '\n'), nil)
}

// Project the marshalled representation, not the caller's Go value: Options.Status
// accepts any, including custom MarshalJSON implementations and nil. RawMessage
// preserves number precision, nulls, and all unrelated fields (including both
// stock price-source families). Only the two direct legacy extreme ranks go.
func projectPanelStatus(data []byte) ([]byte, error) {
	if len(data) == 0 || data[0] != '{' {
		return data, nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	raw := bytes.TrimSpace(doc["extreme_status"])
	if len(raw) == 0 || raw[0] != '{' {
		return data, nil
	}
	var extreme map[string]json.RawMessage
	if err := json.Unmarshal(raw, &extreme); err != nil {
		return nil, err
	}
	_, gainers := extreme["gainers"]
	_, losers := extreme["losers"]
	if !gainers && !losers {
		return data, nil
	}
	delete(extreme, "gainers")
	delete(extreme, "losers")
	projected, err := json.Marshal(extreme)
	if err != nil {
		return nil, err
	}
	doc["extreme_status"] = projected
	return json.Marshal(doc)
}

func addVary(h http.Header, name string) {
	for _, value := range h.Values("Vary") {
		for _, token := range strings.Split(value, ",") {
			if token = strings.TrimSpace(token); token == "*" || strings.EqualFold(token, name) {
				return
			}
		}
	}
	h.Add("Vary", name)
}

// An explicit gzip entry overrides '*'. Invalid or conflicting duplicate
// qualities fail closed; in particular no wildcard can override gzip;q=0.
func acceptsGzip(h http.Header) bool {
	gzipSeen, gzipOK, wildcardSeen, wildcardOK := false, true, false, true
	for _, line := range h.Values("Accept-Encoding") {
		for _, entry := range strings.Split(line, ",") {
			parts := strings.Split(entry, ";")
			token := strings.TrimSpace(parts[0])
			if !strings.EqualFold(token, "gzip") && token != "*" {
				continue
			}
			ok, qualitySeen := true, false
			for _, param := range parts[1:] {
				key, value, found := strings.Cut(strings.TrimSpace(param), "=")
				if !found || !strings.EqualFold(strings.TrimSpace(key), "q") || qualitySeen {
					ok = false
					continue
				}
				qualitySeen = true
				q, valid := encodingQuality(strings.TrimSpace(value))
				ok = ok && valid && q > 0
			}
			if strings.EqualFold(token, "gzip") {
				gzipSeen, gzipOK = true, gzipOK && ok
			} else {
				wildcardSeen, wildcardOK = true, wildcardOK && ok
			}
		}
	}
	if gzipSeen {
		return gzipOK
	}
	return wildcardSeen && wildcardOK
}

func encodingQuality(value string) (float64, bool) {
	// RFC qvalue: 0 or 1, optionally followed by at most three decimals.
	if len(value) == 0 || (value[0] != '0' && value[0] != '1') || len(value) > 5 {
		return 0, false
	}
	if len(value) > 1 {
		if value[1] != '.' {
			return 0, false
		}
		for _, digit := range value[2:] {
			if digit < '0' || digit > '9' || (value[0] == '1' && digit != '0') {
				return 0, false
			}
		}
	}
	q, err := strconv.ParseFloat(value, 64)
	return q, err == nil
}

var gzipWriters = sync.Pool{New: func() any {
	writer, _ := gzip.NewWriterLevel(io.Discard, gzip.BestSpeed)
	return writer
}}

func gzipBytes(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	writer := gzipWriters.Get().(*gzip.Writer)
	writer.Reset(&buf)
	_, err := writer.Write(data)
	closeErr := writer.Close()
	writer.Reset(io.Discard) // Do not retain the previous response buffer in the pool.
	gzipWriters.Put(writer)
	if err != nil {
		return nil, err
	}
	return buf.Bytes(), closeErr
}

// Call only for successful GET status or immutable embedded assets, after all
// authorization/validation/encoding has succeeded. Finish compression before
// committing headers: network write errors must never trigger a second response.
func writeCompressibleBody(w http.ResponseWriter, r *http.Request, data, cachedGzip []byte) {
	addVary(w.Header(), "Accept-Encoding")
	if r.Method == http.MethodGet && acceptsGzip(r.Header) {
		compressed := cachedGzip
		var err error
		if compressed == nil {
			compressed, err = gzipBytes(data)
		}
		if err == nil {
			data = compressed
			w.Header().Set("Content-Encoding", "gzip")
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
