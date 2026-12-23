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

// Public snapshots are immutable between publications. Encode each requested
// representation once, without holding a data-source lock during network writes.
type snapshotResponse func(http.ResponseWriter, *http.Request)

func cachedJSON(value any) snapshotResponse {
	plain := sync.OnceValue(func() statusBody { return encodeStatus(value, false) })
	gzip := sync.OnceValue(func() statusBody { return encodeStatus(value, true) })
	return func(w http.ResponseWriter, r *http.Request) {
		if wantsGzip(r) {
			gzip().write(w)
		} else {
			plain().write(w)
		}
	}
}

// Compression is limited to detached status and public market/offer data.
// Sessions, settings, diagnostics, writes and errors stay uncompressed.
func replyStatus(w http.ResponseWriter, r *http.Request, value any) {
	encodeStatus(value, wantsGzip(r)).write(w)
}

type statusBody struct {
	data       []byte
	compressed bool
}

func encodeStatus(value any, compress bool) statusBody {
	data, err := json.Marshal(value)
	if err != nil {
		return statusBody{}
	}
	data = append(data, '\n')
	if compress {
		if compressed, err := gzipBytes(data); err == nil {
			return statusBody{compressed, true}
		}
	}
	return statusBody{data, false}
}

func (body statusBody) write(w http.ResponseWriter) {
	if body.data == nil {
		addVary(w.Header(), "Accept-Encoding")
		reject(w, http.StatusInternalServerError, "状态数据编码失败，请检查行情源")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	writeEncodedBody(w, body.data, body.compressed)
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

func wantsGzip(r *http.Request) bool {
	return r.Method == http.MethodGet && acceptsGzip(r.Header)
}

// Commit headers only after successful encoding or identity fallback.
func writeEncodedBody(w http.ResponseWriter, data []byte, compressed bool) {
	addVary(w.Header(), "Accept-Encoding")
	if compressed {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}
