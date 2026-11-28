package webpanel

import (
	"embed"
	"net/http"
)

// Separate setup assets keep the existing application bundle unchanged.
//
//go:embed assets/setup.html assets/setup.js assets/setup.css
var setupAssets embed.FS

func serveSetupAsset(w http.ResponseWriter, r *http.Request) bool {
	var path, contentType string
	switch r.URL.Path {
	case "/":
		path = "assets/setup.html"
		contentType = "text/html; charset=utf-8"
	case "/setup.js":
		path = "assets/setup.js"
		contentType = "text/javascript; charset=utf-8"
	case "/setup.css":
		path = "assets/setup.css"
		contentType = "text/css; charset=utf-8"
	default:
		return false
	}
	data, err := setupAssets.ReadFile(path)
	if err != nil {
		reject(w, 500, "设置页面不可用")
		return true
	}
	w.Header().Set("Content-Type", contentType)
	_, _ = w.Write(data)
	return true
}
