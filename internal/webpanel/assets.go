package webpanel

import (
	"embed"
	"net/http"
	"sync"
)

//go:embed assets/index.html assets/app.css assets/app.js
var assets embed.FS

// Each immutable file is read and compressed at most once, shared by aliases.
var assetCache = map[string]func() ([]byte, []byte, error){
	"assets/index.html": cachedAsset("assets/index.html"),
	"assets/app.css":    cachedAsset("assets/app.css"),
	"assets/app.js":     cachedAsset("assets/app.js"),
}

func cachedAsset(name string) func() ([]byte, []byte, error) {
	var once sync.Once
	var data, compressed []byte
	var err error
	return func() ([]byte, []byte, error) {
		once.Do(func() {
			data, err = assets.ReadFile(name)
			if err == nil {
				compressed, _ = gzipBytes(data) // Compression failure may fall back to identity.
			}
		})
		return data, compressed, err
	}
}

func (p *Panel) serveAsset(w http.ResponseWriter, r *http.Request) {
	var name, contentType string
	switch r.URL.Path {
	case "/":
		name = "assets/index.html"
		contentType = "text/html; charset=utf-8"
	case "/app.css", "/assets/app.css":
		name = "assets/app.css"
		contentType = "text/css; charset=utf-8"
	case "/app.js", "/assets/app.js":
		name = "assets/app.js"
		contentType = "text/javascript; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	data, compressed, err := assetCache[name]()
	if err != nil {
		http.Error(w, "页面不可用", 500)
		return
	}
	w.Header().Set("Content-Type", contentType)
	writeCompressibleBody(w, r, data, compressed)
}
