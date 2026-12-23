package webpanel

import (
	"bytes"
	"net/http"
	"testing"

	"marketwatch/internal/blackfriday"
)

func TestBlackFridaySessionAndReadOnly(t *testing.T) {
	p, _ := setupPanel(t)
	calls := 0
	p.opt.BlackFriday = func() *blackfriday.Snapshot {
		calls++
		return &blackfriday.Snapshot{Items: []blackfriday.Deal{{Name: "Test Deal"}}}
	}
	const path = "/api/black-friday"
	if w := request(p, "GET", path, "", nil, ""); w.Code != 401 || calls != 0 {
		t.Fatal("read without session")
	}
	session, csrf := login(t, p)
	if w := request(p, "POST", path, "{}", session, csrf); w.Code != 404 || calls != 0 {
		t.Fatal("unexpected write route")
	}
	if w := request(p, "GET", path, "", session, ""); w.Code != 200 || calls != 1 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("authenticated read failed")
	}

	plain := request(p, "GET", path, "", session, "")
	zipped := transportRequest(p, "GET", path, "", session, "", http.Header{"Accept-Encoding": {"gzip"}})
	if zipped.Code != 200 || zipped.Header().Get("Content-Encoding") != "gzip" || zipped.Header().Get("Cache-Control") != "no-store" || !bytes.Equal(plain.Body.Bytes(), transportBody(t, zipped)) {
		t.Fatal("offer representation differs after compression")
	}
}

func TestOfferResponsesFollowPublicationNotCheckTime(t *testing.T) {
	var cache offerResponses
	first := &blackfriday.Snapshot{Checked: "same", Items: []blackfriday.Deal{{Name: "limited"}}, Refreshing: true}
	later := &blackfriday.Snapshot{Checked: first.Checked, Items: []blackfriday.Deal{}}
	inflight := cache.response(first)
	checkMarketSnapshot(t, inflight, first)
	checkMarketSnapshot(t, cache.response(later), later)
	checkMarketSnapshot(t, inflight, first)
	checkMarketSnapshot(t, cache.response(later), later)
}
