package runtime

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gorilla/websocket"
	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/stockradar"
	"marketwatch/internal/store"
)

func TestStockExtremePolicyFencesOnlyStockAlerts(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	if err := c.EnableStockRadar("", nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	stock := model.Event{ID: "stock", Market: "binance_stocks", Symbol: "AAPL", RuleID: "extreme-binance_stocks-AAPL-5m", Feed: "binance-stock-price", Window: "5m0s", Threshold: 7, Change: 10, Direction: "up", Price: 110, AnchorPrice: 100, QuoteTime: now, AnchorTime: now.Add(-5 * time.Minute), CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	spot := model.Event{ID: "crypto", Market: "binance", Symbol: "BTCUSDT", RuleID: "extreme-binance-BTCUSDT-5m", Window: "5m0s", Threshold: 10, CreatedAt: now, ExpiresAt: now.Add(time.Minute)}
	if err := recordStockPolicyFixture(c, ctx, stock); err == nil {
		t.Fatal("stock notifications must default to off")
	}
	policy := config.StockExtremeConfig(cfg)
	policy.NotifyWechat = true
	policy.Threshold5m = 7
	next := cfg
	next.StockExtreme = &policy
	if err := c.Apply(next, secrets, nil); err != nil {
		t.Fatal(err)
	}
	wrong := stock
	wrong.Threshold = 10
	if err := recordStockPolicyFixture(c, ctx, wrong); err == nil {
		t.Fatal("stock event inherited the crypto threshold")
	}
	wrong = stock
	wrong.WebhookID = "forbidden"
	if err := recordStockPolicyFixture(c, ctx, wrong); err == nil {
		t.Fatal("stock event accepted with webhook identity")
	}
	wrong = stock
	wrong.QuoteTime = now.Add(-time.Minute)
	if err := recordStockPolicyFixture(c, ctx, wrong); err == nil {
		t.Fatal("expired stock quote was persisted")
	}
	if err := recordStockPolicyFixture(c, ctx, stock); err != nil {
		t.Fatal(err)
	}
	if err := c.RecordEvent(ctx, spot); err != nil {
		t.Fatal(err)
	}
	events, err := c.active.db.RecentEvents(ctx, 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("expected two independently configured alert classes: %+v %v", events, err)
	}
	ordinary := seedRepairEvent(t, c, cfg.Rules[0], now)
	if filter := invalidatedBy(next, cfg, secrets, secrets); !filter(stock) || filter(spot) || filter(*ordinary) {
		t.Fatal("stock mute must fence only its own events")
	}
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	stock.ID = "after-mute"
	if err := recordStockPolicyFixture(c, ctx, stock); err == nil {
		t.Fatal("stock event accepted after mute")
	}
	jobs, err := c.active.db.Due(ctx, now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != ordinary.ID {
		t.Fatalf("stock/crypto extremes may not enqueue webhooks: %+v %v", jobs, err)
	}
}

func TestStockMuteFencesCashEventDespiteLegacyRuleCollision(t *testing.T) {
	c, cfg, secrets := reviewController(t, "extreme-binance_stocks-AAPL-5m")
	cfg.Rules[0].Market, cfg.Rules[0].Symbol, cfg.Rules[0].Window = "alpaca", "AAPL", 5*time.Minute
	policy := config.StockExtremeConfig(cfg)
	policy.NotifyWechat = true
	cfg.StockExtreme = &policy
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableStockRadar("", nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	ordinary := seedRepairEvent(t, c, cfg.Rules[0], now)
	stock := stockAlert("collision-cash-event", now, policy.Threshold5m)
	if err := recordStockPolicyFixture(c, ctx, stock); err != nil {
		t.Fatal(err)
	}
	muted := policy
	muted.NotifyWechat = false
	cfg.StockExtreme = &muted
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	if !reviewCancelled(t, c.active.path, stock.ID) {
		t.Fatal("cash-price alert escaped the stock mute fence because an ordinary rule shared its ID")
	}
	if reviewCancelled(t, c.active.path, ordinary.ID) {
		t.Fatal("ordinary equity alert was fenced by the stock mute")
	}
	jobs, err := c.active.db.Due(ctx, now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != ordinary.ID {
		t.Fatalf("ordinary webhook lost after stock mute: %+v, %v", jobs, err)
	}
}

func stockAlert(id string, now time.Time, threshold float64) model.Event {
	return model.Event{ID: id, Market: "binance_stocks", Feed: "binance-stock-price", RuleID: "extreme-binance_stocks-AAPL-5m", Symbol: "AAPL", Window: "5m0s", Threshold: threshold, Change: 25, Direction: "up", Price: 125, AnchorPrice: 100, QuoteTime: now, AnchorTime: now.Add(-5 * time.Minute), CreatedAt: now, ExpiresAt: now.Add(5 * time.Minute)}
}

// Synthetic events in policy/cooldown tests have no live source offer.
// TestStockOfferRevalidatesSourceAtDurableWrite exercises the real recorder.
func recordStockPolicyFixture(c *Controller, ctx context.Context, e model.Event) error {
	return c.recordEvent(ctx, e, func(_ *stockradar.Scanner, _ context.Context, _ model.Event, _ time.Duration, commit func(func(time.Time) error) error) error {
		return commit(func(time.Time) error { return nil })
	})
}

func TestStockRecordCooldownUsesCurrentPolicyAndExactLiveEvents(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	policy := config.StockExtremeConfig(cfg)
	policy.NotifyWechat = true
	policy.Cooldown = time.Hour
	cfg.StockExtreme = &policy
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableStockRadar("", nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	// The scanner can prepare this offer under the old policy. A durable event
	// just outside its 1h cooldown is still inside the new 4h cooldown.
	queued := stockAlert("queued-before-increase", now, policy.Threshold5m)
	prior := stockAlert("prior-live", now.Add(-2*time.Hour), policy.Threshold5m)
	if err := c.active.db.RecordEvent(ctx, prior, false); err != nil {
		t.Fatal(err)
	}
	raised := policy
	raised.Cooldown = 4 * time.Hour
	cfg.StockExtreme = &raised
	queuedResult := make(chan error, 1)
	started := false
	if err := c.Apply(cfg, secrets, func() error {
		started = true
		go func() { queuedResult <- recordStockPolicyFixture(c, ctx, queued) }()
		if !waitForControllerEventGate("recordEvent") {
			return errors.New("queued recorder did not wait for Apply's event gate")
		}
		return nil
	}); err != nil {
		if started {
			<-queuedResult
		}
		t.Fatal(err)
	}
	if err := <-queuedResult; err == nil || !strings.Contains(err.Error(), "cooldown") {
		t.Fatalf("offer queued before the increase must respect the new cooldown: %v", err)
	}
	// Use real Store writes after Apply to prove the final check is based on
	// durable data, not just the snapshot restored at Apply.
	other := stockAlert("other-window", time.Now(), raised.Threshold1h)
	other.Window, other.RuleID = "1h0m0s", "extreme-binance_stocks-AAPL-1h"
	other.AnchorTime = other.QuoteTime.Add(-time.Hour)
	for _, variant := range []struct {
		id   string
		dry  bool
		edit func(*model.Event)
	}{
		{"dry-run", true, func(*model.Event) {}},
		{"test-payload", false, func(e *model.Event) { e.Test = true }},
		{"ordinary-same-rule-id", false, func(e *model.Event) { e.Market, e.Feed = "alpaca", "binance-stock-midpoint" }},
		{"wrong-feed", false, func(e *model.Event) { e.Feed = "binance-stock-midpoint" }},
		{"wrong-symbol", false, func(e *model.Event) { e.Symbol = "MSFT" }},
		{"wrong-window", false, func(e *model.Event) { e.Window = "5m0s" }},
		{"webhook-event", false, func(e *model.Event) { e.WebhookID = "legacy" }},
		{"future-event", false, func(e *model.Event) { e.CreatedAt = now.Add(time.Hour) }},
		{"exact-cooldown-boundary", false, func(e *model.Event) { e.CreatedAt = other.CreatedAt.Add(-raised.Cooldown) }},
	} {
		fake := other
		fake.ID = variant.id
		variant.edit(&fake)
		if err := c.active.db.RecordEvent(ctx, fake, variant.dry); err != nil {
			t.Fatal(err)
		}
	}
	if err := recordStockPolicyFixture(c, ctx, other); err != nil {
		t.Fatalf("irrelevant rows or another window blocked an eligible stock alert: %v", err)
	}
	other.ID = "duplicate-current-window"
	if err := recordStockPolicyFixture(c, ctx, other); err == nil || !strings.Contains(err.Error(), "cooldown") {
		t.Fatalf("duplicate of a just-committed alert was not blocked: %v", err)
	}
	latePrior := stockAlert("durable-after-policy-change", now.Add(-time.Minute), raised.Threshold5m)
	latePrior.Symbol, latePrior.RuleID = "MSFT", "extreme-binance_stocks-MSFT-5m"
	if err := c.active.db.RecordEvent(ctx, latePrior, false); err != nil {
		t.Fatal(err)
	}
	lateOffer := stockAlert("offer-after-policy-change", time.Now(), raised.Threshold5m)
	lateOffer.Symbol, lateOffer.RuleID = latePrior.Symbol, latePrior.RuleID
	if err := recordStockPolicyFixture(c, ctx, lateOffer); err == nil || !strings.Contains(err.Error(), "cooldown") {
		t.Fatalf("final check missed a committed live event absent from the restored snapshot: %v", err)
	}
}

func TestStockRecordRejectsInvalidCooldownTimestamps(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	policy := config.StockExtremeConfig(cfg)
	policy.NotifyWechat = true
	cfg.StockExtreme = &policy
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableStockRadar("", nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	now := time.Now()
	for _, tc := range []struct {
		id   string
		edit func(*model.Event)
	}{
		{"missing-created", func(e *model.Event) { e.CreatedAt = time.Time{} }},
		{"future-created", func(e *model.Event) { e.CreatedAt = now.Add(time.Hour) }},
		{"created-before-quote", func(e *model.Event) { e.CreatedAt = now.Add(-time.Second) }},
		{"already-expired", func(e *model.Event) { e.ExpiresAt = now.Add(-time.Second) }},
	} {
		e := stockAlert(tc.id, now, policy.Threshold5m)
		tc.edit(&e)
		if err := recordStockPolicyFixture(c, ctx, e); err == nil {
			t.Errorf("accepted %s", tc.id)
		}
	}
	events, err := c.active.db.RecentEvents(ctx, 10)
	if err != nil || len(events) != 0 {
		t.Fatalf("invalid timestamps left audit rows: %+v, %v", events, err)
	}
}

func TestStockOfferExpiresWhileWaitingForSQLiteWriter(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	policy := config.StockExtremeConfig(cfg)
	policy.NotifyWechat = true
	cfg.StockExtreme = &policy
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableStockRadar("", nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	locker, err := sql.Open("sqlite", c.active.path)
	if err != nil {
		t.Fatal(err)
	}
	defer locker.Close()
	lock, err := locker.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Rollback()
	if _, err := lock.ExecContext(ctx, "UPDATE events SET created=created"); err != nil {
		t.Fatal(err)
	}
	e := stockAlert("expiring-under-sqlite-writer-lock", time.Now(), policy.Threshold5m)
	e.ExpiresAt = e.CreatedAt.Add(150 * time.Millisecond)
	result := make(chan error, 1)
	go func() { result <- recordStockPolicyFixture(c, ctx, e) }()
	time.Sleep(time.Until(e.ExpiresAt) + 20*time.Millisecond)
	if err := lock.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := <-result; err == nil {
		t.Fatal("an offer expired while waiting on SQLite but was committed after expiry")
	}
	if events, err := c.active.db.RecentEvents(ctx, 10); err != nil || len(events) != 0 {
		t.Fatalf("expired offer left audit rows: %+v, %v", events, err)
	}
}

func TestStockRecorderRejectsAnEventWithoutASourceOffer(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	policy := config.StockExtremeConfig(cfg)
	policy.NotifyWechat = true
	cfg.StockExtreme = &policy
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableStockRadar("", nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := c.RecordEvent(ctx, stockAlert("unsourced", time.Now(), policy.Threshold5m)); err == nil {
		t.Fatal("recorder accepted a stock event without a scanner offer")
	}
	if events, err := c.active.db.RecentEvents(ctx, 10); err != nil || len(events) != 0 {
		t.Fatalf("unsourced event left audit rows: %+v, %v", events, err)
	}
}

func TestStockOfferRevalidatesSourceAtDurableWrite(t *testing.T) {
	for _, mode := range []string{"unchanged", "priceless-close-at-gate", "disconnect-at-gate", "changed-price-at-gate", "priceless-close-at-sqlite-writer"} {
		t.Run(mode, func(t *testing.T) {
			c, cfg, secrets := reviewController(t, "ordinary")
			policy := config.StockExtremeConfig(cfg)
			policy.NotifyWechat = true
			cfg.StockExtreme = &policy
			if err := c.Apply(cfg, secrets, nil); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "cache.json")
			anchor := time.Now().Add(-24*time.Hour - time.Second).UnixMilli()
			cache := fmt.Sprintf(`{"version":1,"catalog_at":%d,"rows":[{"listing":{"symbol":"AAPL"},"quote":{"t":%d,"p":100,"mp":"PRE"},"anchors":[[%d,100]]}]}`, anchor, anchor, anchor<<3|2)
			if err := os.WriteFile(path, []byte(cache), 0600); err != nil {
				t.Fatal(err)
			}
			var checks atomic.Int32
			if err := c.EnableStockRadar(path, func() (string, string, error) {
				checks.Add(1)
				return strings.Repeat("a", 64), "saved", nil
			}); err != nil {
				t.Fatal(err)
			}
			peers := make(chan *websocket.Conn, 1)
			mux := http.NewServeMux()
			mux.HandleFunc("/directory", func(w http.ResponseWriter, _ *http.Request) { fmt.Fprint(w, `{"symbols":[{"symbol":"AAPL"}]}`) })
			mux.HandleFunc("/price", func(w http.ResponseWriter, r *http.Request) {
				u := websocket.Upgrader{}
				if peer, err := u.Upgrade(w, r, nil); err == nil {
					select {
					case peers <- peer:
						_, _, _ = peer.ReadMessage()
					default:
					}
					peer.Close()
				}
			})
			server := httptest.NewServer(mux)
			defer server.Close()
			c.stockRadar.SetURLs(server.URL+"/directory", "ws"+strings.TrimPrefix(server.URL, "http")+"/price")
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() { done <- c.stockRadar.Run(ctx) }()
			defer func() {
				cancel()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(6 * time.Second):
					t.Error("scanner failed to shut down")
				}
			}()
			var peer *websocket.Conn
			select {
			case peer = <-peers:
			case <-time.After(time.Second):
				t.Fatal("loopback price socket never opened")
			}
			waitFor(t, func() bool {
				v := c.stockRadar.Status()
				return v.Connected && v.CatalogError == "" && v.CatalogCount == 1
			})

			var release func()
			sqliteWait := strings.HasSuffix(mode, "sqlite-writer")
			if sqliteWait {
				locker, err := sql.Open("sqlite", c.active.path)
				if err != nil {
					t.Fatal(err)
				}
				defer locker.Close()
				lock, err := locker.BeginTx(ctx, nil)
				if err != nil {
					t.Fatal(err)
				}
				release = func() { _ = lock.Rollback() }
				if _, err := lock.ExecContext(ctx, "UPDATE events SET created=created"); err != nil {
					release()
					t.Fatal(err)
				}
			} else {
				c.eventGate.Lock()
				release = c.eventGate.Unlock
			}
			defer func() {
				if release != nil {
					release()
				}
			}()
			send := func(price, phase string, source int64) {
				t.Helper()
				frame := fmt.Sprintf(`{"e":"price","E":%d,"rates":[{"s":"AAPL","t":%d,"p":%q,"mp":%q}]}`, time.Now().UnixMilli(), source, price, phase)
				if err := peer.WriteMessage(websocket.TextMessage, []byte(frame)); err != nil {
					t.Fatal(err)
				}
			}
			quote := time.Now().UnixMilli()
			send("160", "O", quote)
			waitFor(t, func() bool { return c.stockRadar.Status().FreshCount == 1 })
			if sqliteWait {
				if !waitForStockWriteStage(".recordStockAlert(", "modernc.org/sqlite", "ExecContext") {
					t.Fatal("eligible offer did not enter the blocked SQLite write")
				}
			} else if !waitForControllerEventGate("recordEvent") {
				t.Fatal("eligible offer did not reach the controller gate")
			}
			switch mode {
			case "priceless-close-at-gate", "priceless-close-at-sqlite-writer":
				send("", "C", quote)
				waitFor(t, func() bool { return c.stockRadar.List("AAPL", 0, 1).Items[0].Phase == "C" })
			case "disconnect-at-gate":
				peer.Close()
				waitFor(t, func() bool { return !c.stockRadar.Status().Connected })
			case "changed-price-at-gate":
				send("101", "O", time.Now().UnixMilli())
				waitFor(t, func() bool { return c.stockRadar.List("AAPL", 0, 1).Items[0].Price == 101 })
			}
			before := checks.Load()
			release()
			release = nil
			// The Run loop is synchronous through evaluation. Once its next
			// settings poll starts, the delayed offer has returned from storage.
			waitFor(t, func() bool { return checks.Load() > before })
			events, err := c.active.db.RecentEvents(ctx, 10)
			want := 0
			if mode == "unchanged" {
				want = 1
			}
			if err != nil || len(events) != want || (want == 1 && (events[0].Price != 160 || events[0].AnchorPrice != 100)) {
				t.Fatalf("durable audit events = %+v, %v; want %d current offers", events, err, want)
			}
		})
	}
}

func waitForStockWriteStage(needles ...string) bool {
	var stack [64 << 10]byte
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		n := goruntime.Stack(stack[:], true)
		for _, g := range strings.Split(string(stack[:n]), "\n\n") {
			ok := true
			for _, needle := range needles {
				ok = ok && strings.Contains(g, needle)
			}
			if ok {
				return true
			}
		}
	}
	return false
}

func TestStockDryRunDoesNotPersistOrReuseLiveCooldownsInDryStore(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	policy := config.StockExtremeConfig(cfg)
	policy.NotifyWechat = true
	cfg.StockExtreme = &policy
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableStockRadar("", nil); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	e := stockAlert("live-before-dry-run", time.Now(), policy.Threshold5m)
	if err := recordStockPolicyFixture(c, ctx, e); err != nil {
		t.Fatal(err)
	}
	dry := cfg
	dry.DryRun = true
	if err := c.Apply(dry, secrets, nil); err != nil {
		t.Fatal(err)
	}
	e.ID = "dry-run-offer"
	if err := recordStockPolicyFixture(c, ctx, e); err == nil || c.stockPolicy().NotifyWechat {
		t.Fatalf("stock alerts remained live during dry-run: %v", err)
	}
	if events, err := c.active.db.RecentEvents(ctx, 10); err != nil || len(events) != 0 {
		t.Fatalf("dry-run Store contains a stock notification: %+v, %v", events, err)
	}
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	e.ID = "live-after-dry-run"
	if err := recordStockPolicyFixture(c, ctx, e); err == nil || !strings.Contains(err.Error(), "cooldown") {
		t.Fatalf("switch back forgot the live Store cooldown: %v", err)
	}
}

func TestStockDatabaseSwitchReplacesRestoredCooldowns(t *testing.T) {
	for _, populated := range []bool{false, true} {
		name := "empty"
		if populated {
			name = "populated"
		}
		t.Run(name, func(t *testing.T) {
			c, cfg, secrets := reviewController(t, "ordinary")
			policy := config.StockExtremeConfig(cfg)
			policy.NotifyWechat = true
			cfg.StockExtreme = &policy
			if err := c.Apply(cfg, secrets, nil); err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			prior := stockAlert("source-live", time.Now().Add(-time.Hour), policy.Threshold5m)
			if err := c.active.db.RecordEvent(ctx, prior, false); err != nil {
				t.Fatal(err)
			}
			if err := c.EnableStockRadar("", nil); err != nil {
				t.Fatal(err)
			}
			radar := c.stockRadar
			cached := func(rule string) bool {
				return reflect.ValueOf(radar).Elem().FieldByName("cooldowns").MapIndex(reflect.ValueOf(rule)).IsValid()
			}
			if !cached(prior.RuleID) {
				t.Fatal("source Store cooldown was not loaded")
			}
			next := cfg
			next.Database = filepath.Join(t.TempDir(), "replacement.db")
			replacement := stockAlert("replacement-live", time.Now().Add(-30*time.Minute), policy.Threshold5m)
			replacement.RuleID, replacement.Symbol = "extreme-binance_stocks-MSFT-5m", "MSFT"
			if populated {
				db, err := store.Open(next.Database)
				if err != nil {
					t.Fatal(err)
				}
				err = db.RecordEvent(ctx, replacement, false)
				if closeErr := db.Close(); err != nil || closeErr != nil {
					t.Fatalf("seed replacement: %v, close: %v", err, closeErr)
				}
			}
			failed := errors.New("fixture aborts database switch")
			if err := c.Apply(next, secrets, func() error { return failed }); !errors.Is(err, failed) || c.active.path != cfg.Database || !cached(prior.RuleID) {
				t.Fatalf("failed switch altered the active cooldown snapshot: %v", err)
			}
			if err := c.Apply(next, secrets, func() error { _ = c.Status(); return nil }); err != nil {
				t.Fatal(err)
			}
			if c.stockRadar != radar {
				t.Fatal("database switch replaced the scanner and discarded its price history")
			}
			if cached(prior.RuleID) || cached(replacement.RuleID) != populated {
				t.Fatal("scanner cooldowns do not match the replacement Store")
			}
			if err := recordStockPolicyFixture(c, ctx, stockAlert("new-live", time.Now(), policy.Threshold5m)); err != nil {
				t.Fatalf("source-only cooldown blocked the replacement database: %v", err)
			}
			if populated {
				if !reviewCancelled(t, next.Database, replacement.ID) {
					t.Fatal("inherited notification can replay")
				}
				e := stockAlert("replacement-duplicate", time.Now(), policy.Threshold5m)
				e.Symbol, e.RuleID = replacement.Symbol, replacement.RuleID
				if err := recordStockPolicyFixture(c, ctx, e); err == nil || !strings.Contains(err.Error(), "cooldown") {
					t.Fatalf("replacement Store's fenced audit event did not count toward cooldown: %v", err)
				}
			}
		})
	}
}

func TestStockCooldownRaiseReadsHistoryAfterAcquiringEventGate(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	policy := config.StockExtremeConfig(cfg)
	policy.NotifyWechat = true
	policy.Cooldown = time.Hour
	cfg.StockExtreme = &policy
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.EnableStockRadar("", nil); err != nil {
		t.Fatal(err)
	}
	raised := policy
	raised.Cooldown = 4 * time.Hour
	next := cfg
	next.StockExtreme = &raised
	c.eventGate.Lock()
	done := make(chan error, 1)
	go func() { done <- c.Apply(next, secrets, func() error { _ = c.Status(); return nil }) }()
	// Wait until the real Apply blocks on the gate; sleeping here can miss a
	// bad implementation if preparation happens to take longer than the sleep.
	waiting := waitForControllerEventGate("Apply")
	prior := stockAlert("committed-before-gate-release", time.Now().Add(-2*time.Hour), policy.Threshold5m)
	writeErr := c.active.db.RecordEvent(context.Background(), prior, false)
	c.eventGate.Unlock()
	if err := <-done; !waiting || writeErr != nil || err != nil {
		t.Fatalf("fixture failed: apply waited=%v, write=%v, apply=%v", waiting, writeErr, err)
	}
	cached := reflect.ValueOf(c.stockRadar).Elem().FieldByName("cooldowns")
	if !cached.MapIndex(reflect.ValueOf(prior.RuleID)).IsValid() {
		t.Fatal("cooldown increase loaded its history too early and missed a commit before acquiring the event gate")
	}
}

func waitForControllerEventGate(method string) bool {
	var stack [64 << 10]byte
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		n := goruntime.Stack(stack[:], true)
		for _, g := range strings.Split(string(stack[:n]), "\n\n") {
			if strings.Contains(g, "sync.(*Mutex).Lock") && strings.Contains(g, ".(*Controller)."+method+"(") {
				return true
			}
		}
		goruntime.Gosched()
	}
	return false
}

func TestRepeatedStockExtremeSaveKeepsOrdinaryGeneration(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	original := c.active
	stock := config.StockExtremeConfig(cfg)
	stock.Threshold5m = 2.5
	cfg.StockExtreme = &stock
	if err := c.Apply(cfg, secrets, nil); err != nil || c.active != original {
		t.Fatalf("first isolated stock save changed ordinary generation: %v", err)
	}
	originalRevision := c.revision
	failed := errors.New("fixture commit failed")
	if err := c.Apply(cfg, secrets, func() error { return failed }); !errors.Is(err, failed) || c.active != original || c.revision != originalRevision {
		t.Fatalf("failed repeated stock save changed live state: %v", err)
	}
	calls := 0
	if err := c.Apply(cfg, secrets, func() error { calls++; return nil }); err != nil || calls != 1 || c.active != original {
		t.Fatalf("repeated stock save replaced ordinary monitoring: commit calls=%d, error=%v", calls, err)
	}
}
