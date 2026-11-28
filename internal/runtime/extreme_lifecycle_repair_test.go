package runtime

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/store"
)

func TestRepairControllerIdleStreamsApplyAndStopBounded(t *testing.T) {
	var frames atomic.Int32
	ws := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		now := time.Now()
		err = conn.WriteMessage(websocket.TextMessage, []byte(fmt.Sprintf(`[{"e":"24hrTicker","E":%d,"s":"BTCUSDT","c":"101","o":"100","q":"10000","O":%d,"C":%d}]`, now.UnixMilli(), now.Add(-24*time.Hour).UnixMilli(), now.UnixMilli())))
		if err == nil {
			frames.Add(1)
		}
		for {
			if _, _, err = conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer ws.Close()
	cfg := testConfig(t)
	cfg.Rules = nil
	cfg.Markets = &config.MarketsConfig{}
	e := config.DefaultExtremeConfig()
	e.NotifyWechat = false
	cfg.Extreme = &e
	c := newController(t, cfg, nil)
	u := "ws" + strings.TrimPrefix(ws.URL, "http")
	c.extremeScanner.SetURLs(u, u)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	defer cancel()
	waitFor(t, func() bool {
		st := statusMap(t, c)["extreme_status"].(map[string]any)
		return frames.Load() >= 2 && st["last_receive"] != ""
	})
	// Give each stream time to block in the next read after a valid frame.
	time.Sleep(20 * time.Millisecond)
	cfg.PollInterval = 2 * time.Second
	applied := make(chan error, 1)
	go func() { applied <- c.Apply(cfg, nil, nil) }()
	select {
	case err := <-applied:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Apply stuck on idle streams")
	}
	waitFor(t, func() bool { return frames.Load() >= 4 })
	time.Sleep(20 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("shutdown stuck on idle streams")
	}
}

func TestRepairControllerRestoresConfiguredRangeAndReplacesDatabaseCooldown(t *testing.T) {
	cfg := testConfig(t)
	cfg.DryRun = false
	cfg.Rules = nil
	cfg.Markets = &config.MarketsConfig{}
	cfg.Database = filepath.Join(t.TempDir(), "first.db")
	e := config.DefaultExtremeConfig()
	e.Cooldown = 8 * time.Hour
	cfg.Extreme = &e
	prior := model.Event{ID: "five-hours-old", RuleID: "extreme-binance-BTCUSDT-24h", Market: "binance", Symbol: "BTCUSDT", Window: "24h0m0s", CreatedAt: time.Now().Add(-5 * time.Hour)}
	seed := func(path string, event model.Event) {
		db, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.RecordEvent(context.Background(), event, false); err != nil {
			t.Fatal(err)
		}
	}
	seed(cfg.Database, prior)
	c, err := New(cfg, filepath.Join(t.TempDir(), "config.yaml"), nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.active.close()
	// Read-only reflection verifies actual in-memory restoration, not merely the duration.
	alerts := reflect.ValueOf(c.extremeScanner).Elem().FieldByName("lastAlerts")
	if !alerts.MapIndex(reflect.ValueOf("BTCUSDT:24h")).IsValid() {
		t.Fatal("five-hour event was not restored for eight-hour policy")
	}
	oldScanner := c.extremeScanner
	u := "ws://127.0.0.1:1"
	c.extremeScanner.SetURLs(u, u)
	cfg.Database = filepath.Join(t.TempDir(), "second.db")
	prior.ID = "new-db-prior"
	prior.Symbol = "ETHUSDT"
	prior.RuleID = "extreme-binance-ETHUSDT-24h"
	seed(cfg.Database, prior)
	if err := c.Apply(cfg, nil, nil); err != nil {
		t.Fatal(err)
	}
	if oldScanner == c.extremeScanner {
		t.Fatal("different database reused scanner cooldown memory")
	}
	alerts = reflect.ValueOf(c.extremeScanner).Elem().FieldByName("lastAlerts")
	if alerts.MapIndex(reflect.ValueOf("BTCUSDT:24h")).IsValid() || !alerts.MapIndex(reflect.ValueOf("ETHUSDT:24h")).IsValid() {
		t.Fatal("database-local cooldowns leaked or were not restored")
	}
	spot, futures := c.extremeScanner.URLs()
	if spot != u || futures != u {
		t.Fatal("source override lost on database change")
	}
}
