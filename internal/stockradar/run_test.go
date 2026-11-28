package stockradar

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func waitFor(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("state not reached")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestRunReadsOfficialShapedDirectoryAndClearStopsStream(t *testing.T) {
	const fixtureKey = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	var clear atomic.Bool
	var badRequests atomic.Int32
	streamExit := make(chan struct{}, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/sapi/v1/equity/market/exchangeInfo", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.RawQuery != "" || r.Header.Get("X-MBX-APIKEY") != fixtureKey {
			badRequests.Add(1)
		}
		fmt.Fprint(w, `{"symbols":[{"symbol":"XLF","tradability":"BUY_SELL"},{"symbol":"SPY","tradability":"BUY_SELL"}]}`)
	})
	mux.HandleFunc("/equity/ws/price", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-MBX-APIKEY") != "" {
			badRequests.Add(1)
		}
		u := websocket.Upgrader{}
		c, err := u.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		if c.WriteMessage(websocket.TextMessage, priceFrame("SPY", "697.434", "O", time.Now().UnixMilli())) != nil {
			return
		}
		_, _, _ = c.ReadMessage()
		select {
		case streamExit <- struct{}{}:
		default:
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	path := filepath.Join(t.TempDir(), "radar.json")
	s := New(path, func() (string, string, error) {
		if clear.Load() {
			return "", "clear", nil
		}
		return fixtureKey, "revision", nil
	}, nil, nil, nil)
	s.catalogURL = server.URL + "/sapi/v1/equity/market/exchangeInfo"
	s.streamURL = "ws" + strings.TrimPrefix(server.URL, "http") + "/equity/ws/price"
	s.settingsInterval = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	result := make(chan error, 1)
	go func() { result <- s.Run(ctx) }()
	waitFor(t, func() bool {
		v := s.Status()
		return v.CatalogCount == 2 && v.FreshCount == 1 && v.UnavailableCount == 1
	})
	waitFor(t, func() bool { info, err := os.Stat(path); return err == nil && info.Mode().Perm() == 0600 })
	data, err := os.ReadFile(path)
	if err != nil || strings.Contains(string(data), fixtureKey) || strings.Contains(string(data), "revision") {
		t.Fatalf("cache includes secret material or unreadable: %v", err)
	}
	clear.Store(true)
	waitFor(t, func() bool { v := s.Status(); return !v.Connected && v.CatalogCount == 0 })
	select {
	case <-streamExit:
	case <-time.After(time.Second):
		t.Fatal("socket remained open on clear")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("cache remained after clear: %v", err)
	}
	cancel()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("Run did not shut down")
	}
	if badRequests.Load() != 0 {
		t.Fatal("credential left the catalog request or query changed")
	}
}
