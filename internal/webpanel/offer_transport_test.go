package webpanel

import (
	"fmt"
	"net/http/httptest"
	"testing"

	"marketwatch/internal/blackfriday"
	"marketwatch/internal/config"
)

func BenchmarkOffersResponse(b *testing.B) {
	var p Panel
	var view blackfriday.Snapshot
	for i := range 240 {
		view.Items = append(view.Items, blackfriday.Deal{Cat: "AI 编程", Name: fmt.Sprintf("AI 开发工具 %d", i), Brand: fmt.Sprintf("品牌 %d", i%60), Price: "首年半价", URL: fmt.Sprintf("https://example.org/plans/%d", i), Kind: "限时优惠", Note: "仅限新用户"})
	}
	p.opt.BlackFriday = func() *blackfriday.Snapshot { return &view }
	req := httptest.NewRequest("GET", "/api/black-friday", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	b.ReportAllocs()
	var n int
	for b.Loop() {
		w := httptest.NewRecorder()
		p.readAPI(w, req, config.Config{})
		if w.Code != 200 || w.Body.Len() == 0 {
			b.Fatal("empty response")
		}
		n = w.Body.Len()
	}
	b.ReportMetric(float64(n), "wire-B/op")
}
