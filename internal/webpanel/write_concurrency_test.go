package webpanel

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type pausedUpload struct {
	source  *strings.Reader
	started chan struct{}
	resume  chan struct{}
}

func (u *pausedUpload) Read(b []byte) (int, error) {
	if u.started != nil {
		close(u.started)
		u.started = nil
		<-u.resume
	}
	return u.source.Read(b)
}

func TestSlowUploadAllowsReadsAndLogout(t *testing.T) {
	p, _ := setupPanel(t)
	session, csrf := login(t, p)
	revision := p.revision
	started, resume := make(chan struct{}), make(chan struct{})
	release := sync.OnceFunc(func() { close(resume) })
	defer release()
	body := &pausedUpload{strings.NewReader(`{"revision":"` + revision + `","market":"alpaca","symbols":["QQQ"]}`), started, resume}
	r := httptest.NewRequest(http.MethodPost, "https://panel.test/api/watchlist", body)
	r.AddCookie(session)
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-CSRF-Token", csrf)
	upload := make(chan int, 1)
	go func() {
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		upload <- w.Code
	}()
	select {
	case <-started:
	case status := <-upload:
		t.Fatalf("upload returned %d before reading its body", status)
	case <-time.After(2 * time.Second):
		t.Fatal("panel never started reading the upload")
	}

	// Keep the upload paused until the same session has read settings and signed out.
	done := make(chan int, 2)
	go func() {
		done <- request(p, "GET", "/api/settings", "", session, "").Code
		done <- request(p, "POST", "/api/logout", "{}", session, csrf).Code
	}()
	for _, op := range []string{"read", "logout"} {
		select {
		case code := <-done:
			if code != http.StatusOK {
				t.Errorf("%s returned %d", op, code)
			}
		case <-time.After(2 * time.Second):
			t.Errorf("unfinished upload blocked %s", op)
			release()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatalf("%s did not resume", op)
			}
		}
	}
	release()
	select {
	case code := <-upload:
		if code != http.StatusUnauthorized || p.revision != revision || len(p.cfg.Markets.Alpaca.Symbols) != 0 {
			t.Errorf("upload escaped logout: status=%d changed=%v", code, p.revision != revision)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("upload never finished after release")
	}
}

func TestWriteRejectsNonJSONWithoutReadingUpload(t *testing.T) {
	p, _ := setupPanel(t)
	session, csrf := login(t, p)
	body := strings.NewReader("not JSON")
	r := httptest.NewRequest(http.MethodPost, "https://panel.test/api/watchlist", body)
	r.AddCookie(session)
	r.Header.Set("Content-Type", "text/plain")
	r.Header.Set("X-CSRF-Token", csrf)
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest || int64(body.Len()) != body.Size() {
		t.Errorf("invalid upload: status=%d unread=%d", w.Code, body.Len())
	}
}

func TestWriteRejectsOversizedValidPrefix(t *testing.T) {
	p, _ := setupPanel(t)
	session, csrf := login(t, p)
	revision := p.revision
	body := `{"revision":"` + revision + `","market":"alpaca","symbols":["QQQ"]}`
	body += strings.Repeat(" ", maxJSONBodyBytes-len(body)+1)
	w := request(p, "POST", "/api/watchlist", body, session, csrf)
	if w.Code != http.StatusBadRequest || p.revision != revision || len(p.cfg.Markets.Alpaca.Symbols) != 0 {
		t.Errorf("oversized upload: status=%d changed=%v", w.Code, p.revision != revision)
	}
}
