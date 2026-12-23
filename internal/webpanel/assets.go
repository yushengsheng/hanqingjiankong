package webpanel

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"io"
	"net/http"
	"sync"
)

//go:embed assets/index.html.gz
var indexGzip []byte

//go:embed assets/app.css.gz
var cssGzip []byte

//go:embed assets/app.js.gz
var jsGzip []byte

//go:embed assets/logo.png
var logoPNG []byte

const logoPath = "/assets/logo.png"

func serveLogo(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "image/png")
	writeEncodedBody(w, logoPNG, false)
}

// Direct and /assets aliases share one identity copy, created only if requested.
var indexAsset = cachedAsset(indexGzip)
var cssAsset = cachedAsset(cssGzip)
var jsAsset = cachedAsset(jsGzip)

func cachedAsset(compressed []byte) func(bool) ([]byte, error) {
	identity := sync.OnceValues(func() ([]byte, error) {
		reader, err := gzip.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		return io.ReadAll(reader)
	})
	return func(encoded bool) ([]byte, error) {
		if encoded {
			return compressed, nil
		}
		return identity()
	}
}

func (p *Panel) serveAsset(w http.ResponseWriter, r *http.Request) {
	var read func(bool) ([]byte, error)
	var contentType string
	switch r.URL.Path {
	case "/":
		read, contentType = indexAsset, "text/html; charset=utf-8"
	case logoPath:
		serveLogo(w)
		return
	case "/app.css", "/assets/app.css":
		read, contentType = cssAsset, "text/css; charset=utf-8"
	case "/app.js", "/assets/app.js":
		read, contentType = jsAsset, "text/javascript; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	compressed := wantsGzip(r)
	data, err := read(compressed)
	if err != nil {
		http.Error(w, "页面不可用", 500)
		return
	}
	w.Header().Set("Content-Type", contentType)
	writeEncodedBody(w, data, compressed)
}
