package webpanel

import (
	"bytes"
	"net/http/httptest"
	"os"
	"testing"
)

func TestCachedAssetsKeepExactContentWithSmallerWireBodies(t *testing.T) {
	for name, packed := range map[string][]byte{"app.js": jsGzip, "app.css": cssGzip, "index.html": indexGzip} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile("assets/" + name)
			if err != nil {
				t.Fatal(err)
			}
			fast, err := gzipBytes(raw)
			if err != nil || len(packed) >= len(fast) {
				t.Fatalf("static = %d bytes, fast dynamic encoding = %d, err = %v", len(packed), len(fast), err)
			}
			read := cachedAsset(packed)
			compressed, err := read(true)
			if err != nil || &compressed[0] != &packed[0] {
				t.Fatal("gzip response must use the embedded buffer")
			}
			first, err := read(false)
			if err != nil || !bytes.Equal(raw, first) {
				t.Fatal("static compression changed the original content")
			}
			again, err := read(false)
			if err != nil || &first[0] != &again[0] {
				t.Fatal("identity cache changed between reads")
			}
		})
	}
}

func BenchmarkAssetsInitial(b *testing.B) {
	for _, coding := range []string{"gzip", "identity"} {
		b.Run(coding, func(b *testing.B) {
			var p Panel
			r := httptest.NewRequest("GET", "/", nil)
			r.Header.Set("Accept-Encoding", coding)
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				indexAsset, cssAsset, jsAsset = cachedAsset(indexGzip), cachedAsset(cssGzip), cachedAsset(jsGzip)
				for _, path := range []string{"/", "/app.js", "/app.css"} {
					r.URL.Path = path
					w := httptest.NewRecorder()
					p.serveAsset(w, r)
					if w.Code != 200 || w.Body.Len() < 5000 {
						b.Fatal("bad response")
					}
				}
			}
		})
	}
}
