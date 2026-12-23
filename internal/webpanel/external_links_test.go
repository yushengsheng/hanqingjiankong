package webpanel

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"reflect"
	"testing"

	"marketwatch/internal/config"
)

const linksEndpoint = "/api/external-links"

func readLinkSettings(t *testing.T, p *Panel, cookie *http.Cookie) Settings {
	t.Helper()
	w := request(p, "GET", "/api/settings", "", cookie, "")
	var doc Settings
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &doc) != nil ||
		doc.Revision != p.revision || !bytes.Contains(w.Body.Bytes(), []byte(`"external_links":`)) {
		t.Fatalf("invalid settings response, status %d", w.Code)
	}
	return doc
}

func TestExternalLinksLifecycle(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	settings := readLinkSettings(t, p, cookie)
	links := settings.ExternalLinks
	if links == nil || links.Revision == "" || links.Items == nil || len(links.Items) != 0 {
		t.Fatal("expected empty custom links with their own revision")
	}
	p.opt.Apply = func(config.Config, map[string]string, func() error) error {
		t.Fatal("saving links must not reload monitoring")
		return nil
	}
	save := func(items, want []externalLink) {
		t.Helper()
		body := mustJSON(externalLinks{Revision: links.Revision, Items: items})
		w := request(p, "POST", linksEndpoint, string(body), cookie, csrf)
		var saved externalLinks
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &saved) != nil ||
			saved.Revision == links.Revision || !reflect.DeepEqual(saved.Items, want) {
			t.Fatalf("unexpected save result, status %d", w.Code)
		}
		links = readLinkSettings(t, p, cookie).ExternalLinks
		if !reflect.DeepEqual(links, &saved) || p.revision != settings.Revision {
			t.Fatal("save and reload differ, or monitoring revision changed")
		}
	}
	first := externalLink{"行情", "https://example.org/行情?a=1&b=2#tab"}
	second := externalLink{"资讯", "http://example.org:8080/"}
	save([]externalLink{{" 行情 ", first.URL + " "}, second}, []externalLink{first, second})
	edited := []externalLink{{"市场", "https://example.org/markets"}, second}
	save(edited, edited)
	fi, err := os.Stat(p.opt.StatePath + ".links.json")
	if err != nil || fi.Mode().Perm() != 0600 {
		t.Fatal("missing or non-private links file")
	}
	if _, err := os.Stat(p.opt.StatePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("saving links wrote monitoring state")
	}
	opt := p.opt
	opt.Config, opt.Secrets = p.cfg, p.secrets
	p, err = New(opt)
	if err != nil {
		t.Fatal(err)
	}
	cookie, csrf = login(t, p)
	if !reflect.DeepEqual(readLinkSettings(t, p, cookie).ExternalLinks, links) {
		t.Fatal("links changed on restart")
	}
	save([]externalLink{second}, []externalLink{second})
	save([]externalLink{}, []externalLink{})
}

func TestExternalLinksPermissionsAndValidation(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	links := readLinkSettings(t, p, cookie).ExternalLinks
	links.Items = []externalLink{{"站点", "https://example.org"}}
	body := string(mustJSON(links))
	if w := request(p, "POST", linksEndpoint, body, nil, csrf); w.Code != 401 {
		t.Fatalf("unauthenticated status %d", w.Code)
	}
	if w := request(p, "POST", linksEndpoint, body, cookie, ""); w.Code != 403 {
		t.Fatalf("missing CSRF status %d", w.Code)
	}
	foreign := http.Header{"Origin": {"https://other.invalid"}}
	if w := transportRequest(p, "POST", linksEndpoint, body, cookie, csrf, foreign); w.Code != 403 {
		t.Fatalf("foreign origin status %d", w.Code)
	}
	invalid := []string{`{}`, `{"items":null}`, `{"items":[],"items":[]}`, `{"items":[],"extra":1}`}
	for _, address := range []string{"", "/markets", "//example.org", "javascript:alert(1)", "data:,text", "ftp://example.org",
		"https://@example.org", "https://", "https://:443", "https://example.org:65536", "https://example.org/a b", `https://example.org\path`} {
		links.Items[0].URL = address
		invalid = append(invalid, string(mustJSON(links)))
	}
	links.Items[0] = externalLink{"  ", "https://example.org"}
	invalid = append(invalid, string(mustJSON(links)))
	for i, raw := range invalid {
		if w := request(p, "POST", linksEndpoint, raw, cookie, csrf); w.Code != 400 {
			t.Fatalf("invalid link case %d returned %d", i, w.Code)
		}
	}
	if _, err := os.Stat(p.opt.StatePath + ".links.json"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("rejected requests wrote links")
	}
}

func TestExternalLinksConcurrentEditsAndIsolation(t *testing.T) {
	p, _ := setupPanel(t)
	cookie, csrf := login(t, p)
	settings := readLinkSettings(t, p, cookie)
	status := make(chan int, 2)
	for _, name := range []string{"甲", "乙"} {
		go func() {
			body := externalLinks{Revision: settings.ExternalLinks.Revision, Items: []externalLink{{name, "https://example.org"}}}
			status <- request(p, "POST", linksEndpoint, string(mustJSON(body)), cookie, csrf).Code
		}()
	}
	a, b := <-status, <-status
	if !(a == 200 && b == 409 || a == 409 && b == 200) {
		t.Fatalf("concurrent save statuses %d, %d", a, b)
	}
	winner := readLinkSettings(t, p, cookie).ExternalLinks
	settings.PollInterval = "45s"
	if w := request(p, "POST", "/api/settings", string(mustJSON(settings)), cookie, csrf); w.Code != 200 {
		t.Fatalf("monitoring update returned %d", w.Code)
	}
	if len(winner.Items) != 1 || !reflect.DeepEqual(readLinkSettings(t, p, cookie).ExternalLinks, winner) {
		t.Fatal("monitoring save overwrote links")
	}
}

func TestExternalLinksCorruptionIsIsolated(t *testing.T) {
	p, _ := setupPanel(t)
	path := p.opt.StatePath + ".links.json"
	if err := os.WriteFile(path, []byte("null"), 0600); err != nil {
		t.Fatal(err)
	}
	cookie, csrf := login(t, p)
	settings := readLinkSettings(t, p, cookie)
	if settings.ExternalLinks != nil || settings.Markets == nil {
		t.Fatal("broken links must be null without affecting other settings")
	}
	if w := request(p, "POST", "/api/settings", string(mustJSON(settings)), cookie, csrf); w.Code != 200 {
		t.Fatalf("monitoring save returned %d", w.Code)
	}
	if w := request(p, "POST", linksEndpoint, `{"revision":"stale","items":[]}`, cookie, csrf); w.Code != 500 {
		t.Fatalf("broken links status %d", w.Code)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "null" {
		t.Fatal("broken links overwritten")
	}
}
