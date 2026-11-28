// Package runtime owns the hot-reloadable market monitor lifecycle.
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"syscall"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/extreme"
	"marketwatch/internal/model"
	"marketwatch/internal/monitor"
	"marketwatch/internal/stockradar"
	"marketwatch/internal/store"
	"marketwatch/internal/webhook"
)

// Controller owns its database lock from New until Run returns. Cancel Run's
// context to stop; a controller cannot be run again after it has stopped.
// Callers must not mutate configuration slices concurrently with New or Apply.
type Controller struct {
	update          sync.Mutex
	eventGate       sync.Mutex
	mu              sync.RWMutex
	active          *generation
	configPath      string
	logger          *slog.Logger
	out             io.Writer
	running, closed bool
	revision        uint64
	lastTick        time.Time
	results         []monitor.Result
	watchQuotes     []monitor.Observation
	root            context.Context
	extremeScanner  *extreme.Scanner
	spotDirectory   *extreme.SpotDirectory
	spotPolicyWake  chan struct{}
	stockRadar      *stockradar.Scanner
	marketCapPath   string
}

type generation struct {
	cfg     config.Config
	db      *store.Store
	lock    *os.File
	path    string
	monitor *monitor.Monitor
	cancel  context.CancelFunc
	done    chan struct{}
	runners []FeedRunner
	secrets map[string]string
	logged  map[string]loggedResult
}

// New prepares providers and storage without polling or sending a webhook.
func New(cfg config.Config, configPath string, secrets map[string]string, logger *slog.Logger, out io.Writer) (*Controller, error) {
	if logger == nil {
		logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	if out == nil {
		out = io.Discard
	}
	abs, err := filepath.Abs(configPath)
	if err != nil {
		return nil, errors.New("configuration path unavailable")
	}
	c := &Controller{configPath: abs, logger: logger, out: out, revision: 1}
	c.extremeScanner = extreme.NewScanner(scannerConfig(cfg), c, logger)
	g, err := c.prepare(cfg, secrets)
	if err != nil {
		return nil, err
	}
	if err := restoreScanner(c.extremeScanner, g.db, cfg); err != nil {
		g.close()
		return nil, err
	}
	c.active = g
	return c, nil
}

func (c *Controller) RecordEvent(ctx context.Context, e model.Event) error {
	return c.recordEvent(ctx, e, (*stockradar.Scanner).CommitAlert)
}

func (c *Controller) recordEvent(ctx context.Context, e model.Event, commitStock func(*stockradar.Scanner, context.Context, model.Event, time.Duration, func(func(time.Time) error) error) error) error {
	c.eventGate.Lock()
	defer c.eventGate.Unlock()
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.closed || c.active == nil || c.active.db == nil {
		return errors.New("monitor not active")
	}
	if !extremeEvent(e) {
		return errors.New("invalid extreme notification identity")
	}
	policy := scannerConfig(c.active.cfg)
	stock := e.Market == stockradar.Market
	if stock {
		if c.stockRadar == nil || c.active.cfg.DryRun || e.Test {
			return errors.New("stock notification runtime unavailable")
		}
		policy = config.StockExtremeConfig(c.active.cfg)
	}
	if !policy.Enabled || !policy.NotifyWechat {
		return errors.New("extreme notification policy changed")
	}
	threshold := map[string]float64{"5m0s": policy.Threshold5m, "1h0m0s": policy.Threshold1h, "4h0m0s": policy.Threshold4h, "24h0m0s": policy.Threshold24h}[e.Window]
	if threshold <= 0 || threshold != e.Threshold {
		return errors.New("extreme notification threshold changed")
	}
	if stock {
		if err := recordStockAlert(ctx, c.active.db, e, policy.Cooldown, func(ctx context.Context, commit func(func(time.Time) error) error) error {
			return commitStock(c.stockRadar, ctx, e, policy.Cooldown, commit)
		}); err != nil {
			return err
		}
		// Keep this update inside eventGate: recorder return can race with Apply
		// even though the database write itself cannot.
		c.stockRadar.RememberRecordedAlert(e)
		return nil
	}
	return c.active.db.RecordEvent(ctx, e, c.active.cfg.DryRun)
}

// recordStockAlert runs under eventGate. The scanner's cached cooldown is an
// early filter; only committed history in the active Store can authorize a write.
func recordStockAlert(ctx context.Context, db *store.Store, e model.Event, cooldown time.Duration, commit func(context.Context, func(func(time.Time) error) error) error) error {
	now := time.Now()
	freshUntil := e.QuoteTime.Add(stockradar.FreshAge)
	if e.ID == "" || e.QuoteTime.IsZero() || !now.Before(freshUntil) || e.CreatedAt.Before(e.QuoteTime) || e.CreatedAt.After(now) || !now.Before(e.ExpiresAt) {
		return errors.New("stock notification timestamps or identity are invalid or stale")
	}
	deadline := now.Add(5 * time.Second)
	for _, limit := range []time.Time{freshUntil, e.ExpiresAt} {
		if limit.Before(deadline) {
			deadline = limit
		}
	}
	ctx, cancel := context.WithDeadline(ctx, deadline)
	defer cancel()

	// Compare trigger timestamps, including any newer committed trigger. A
	// queued offer must not move the last-trigger time backwards across Apply.
	since := e.CreatedAt.Add(-cooldown)
	events, err := db.EventsSince(ctx, since)
	if err != nil {
		return errors.New("stock notification cooldown lookup failed")
	}
	now = time.Now()
	for _, prior := range events {
		if prior.RuleID == e.RuleID && prior.ID != "" && !prior.Test && prior.CreatedAt.After(since) && !prior.CreatedAt.After(now) && stockradar.IsAlert(prior) {
			return errors.New("stock notification cooldown active")
		}
	}
	if !time.Now().Before(deadline) {
		return errors.New("stock notification recording deadline elapsed")
	}
	return db.RecordEventWithCommitCheck(ctx, e, func(write func(func(time.Time) error) error) error {
		return commit(ctx, write)
	})
}

// EnableStockRadar is called before Run and only by web mode, where the
// independently managed directory credential is available. An optional local
// market cap file is read by a separate worker only after Run starts.
func (c *Controller) EnableStockRadar(path string, key func() (string, string, error), marketCapPath ...string) error {
	c.update.Lock()
	defer c.update.Unlock()
	if c.running || c.closed || c.stockRadar != nil {
		return errors.New("stock radar already initialized or controller started")
	}
	if len(marketCapPath) > 1 {
		return errors.New("only one stock market cap import is supported")
	}
	events, err := stockEvents(c.active)
	if err != nil {
		return err
	}
	s := stockradar.New(path, key, c.stockPolicy, stockradar.DurableRecorder(c.RecordEvent), c.logger)
	s.RestoreCooldowns(events)
	c.mu.Lock()
	c.stockRadar = s
	if len(marketCapPath) == 1 {
		c.marketCapPath = marketCapPath[0]
	}
	c.mu.Unlock()
	return nil
}

func (c *Controller) stockPolicy() extreme.Config {
	c.mu.RLock()
	defer c.mu.RUnlock()
	policy := config.StockExtremeConfig(c.active.cfg)
	policy.NotifyWechat = policy.NotifyWechat && !c.active.cfg.DryRun && !c.closed
	return policy
}

func (c *Controller) StockSymbols(search string, offset, limit int) stockradar.ListView {
	c.mu.RLock()
	radar := c.stockRadar
	c.mu.RUnlock()
	if radar == nil {
		return stockradar.ListView{Items: []stockradar.ListItem{}, MarketCapView: stockradar.MarketCapView{MarketCapGeneration: "none", MarketCapStatus: "absent"}}
	}
	return radar.List(search, offset, limit)
}

// EnableSpotDirectory opts web mode into public metadata collection before Run.
func (c *Controller) EnableSpotDirectory(d *extreme.SpotDirectory) error {
	c.update.Lock()
	defer c.update.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	if d == nil || c.running || c.closed || c.spotDirectory != nil {
		return errors.New("spot directory invalid, already initialized, or controller started")
	}
	c.spotDirectory = d
	c.spotPolicyWake = make(chan struct{}, 1)
	c.extremeScanner.SetSpotDirectory(d)
	return nil
}

func (c *Controller) SpotSymbols(search string, offset, limit int) extreme.SpotDirectoryView {
	c.mu.RLock()
	d := c.spotDirectory
	c.mu.RUnlock()
	if d == nil {
		return extreme.SpotDirectoryView{Items: []extreme.SpotDirectoryItem{}}
	}
	return d.List(search, offset, limit)
}

func (c *Controller) spotDirectoryEnabled() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return !c.closed && scannerConfig(c.active.cfg).Enabled
}

func (c *Controller) wakeSpotDirectory() {
	select {
	case c.spotPolicyWake <- struct{}{}:
	default:
	}
}

func stockEvents(g *generation) ([]model.Event, error) {
	if g.cfg.DryRun {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	events, err := g.db.EventsSince(ctx, time.Now().Add(-config.StockExtremeConfig(g.cfg).Cooldown))
	if err != nil {
		return nil, errors.New("stock cooldown restore failed")
	}
	return events, nil
}

func (c *Controller) prepare(cfg config.Config, secrets map[string]string) (*generation, error) {
	cfg = config.WithProviderDefaults(cfg)
	cfg.Rules = append([]model.Rule(nil), cfg.Rules...)
	if cfg.Markets != nil {
		normalized, err := config.WithMarkets(cfg, *cfg.Markets)
		if err != nil {
			return nil, err
		}
		cfg = normalized
	}
	// Marshal shares the config package's strict validation without filesystem
	// or network effects, including provider URL and retention constraints.
	if _, err := config.Marshal(cfg); err != nil {
		return nil, err
	}
	lookup := func(name string) string {
		if value, exists := secrets[name]; exists {
			return value
		}
		return os.Getenv(name)
	}
	client := &http.Client{Timeout: cfg.RequestTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	watchlist := ConfigWatchlist(cfg)
	feeds, observations := BuildFeeds(cfg, client, lookup)
	var sender monitor.Sender
	if !cfg.DryRun && len(cfg.Rules) > 0 {
		if cfg.Alerts != nil {
			var err error
			sender, err = PrepareNamedSender(cfg, lookup)
			if err != nil {
				return nil, err
			}
		} else {
			headers := map[string]string{}
			if raw := lookup(cfg.Webhook.HeadersEnv); raw != "" {
				if json.Unmarshal([]byte(raw), &headers) != nil {
					return nil, errors.New("webhook headers must be a JSON string map")
				}
			}
			var err error
			sender, err = webhook.New(lookup(cfg.Webhook.URLEnv), headers, cfg.Webhook.Timeout, cfg.Webhook.AllowHTTP)
			if err != nil {
				return nil, errors.New("invalid webhook configuration")
			}
		}
	}
	path := cfg.Database
	if !filepath.IsAbs(path) {
		path = filepath.Join(filepath.Dir(c.configPath), path)
	}
	if cfg.DryRun {
		path += ".dry-run"
	}
	g := &generation{cfg: cfg, path: path, runners: RunnableFeeds(feeds, observations), secrets: cloneValues(secrets)}
	if c.active != nil && c.active.path == path {
		// A replacement monitor may share storage while inactive, but never
		// acquires a second Flock or closes the active generation's handle.
		g.db = c.active.db
	} else {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return nil, errors.New("database directory unavailable")
		}
		lock, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0600)
		if err != nil {
			return nil, errors.New("database lock unavailable")
		}
		if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
			lock.Close()
			return nil, errors.New("database already owned by another monitor")
		}
		g.lock = lock
		g.db, err = store.Open(path)
		if err != nil {
			g.close()
			return nil, errors.New("database unavailable")
		}
	}
	var err error
	g.monitor, err = monitor.New(monitor.Options{Store: g.db, Rules: cfg.Rules, Feeds: feeds, Watchlist: watchlist, ObservationFeeds: observations, Sender: sender, DryRun: cfg.DryRun, TTL: cfg.Webhook.TTL, HistoryRetention: cfg.HistoryRetention, RequestTimeout: cfg.RequestTimeout, RetryInterval: cfg.Webhook.RetryInterval, MaxAttempts: cfg.Webhook.MaxAttempts, Retryable: webhook.Retryable, Logger: c.logger})
	if err != nil {
		g.close()
		return nil, errors.New("invalid monitor configuration")
	}
	return g, nil
}

func (g *generation) close() {
	if g.lock != nil {
		if g.db != nil {
			_ = g.db.Close()
		}
		_ = syscall.Flock(int(g.lock.Fd()), syscall.LOCK_UN)
		_ = g.lock.Close()
	}
}

func (c *Controller) tick(ctx context.Context, g *generation) {
	now := time.Now().UTC()
	results := g.monitor.Tick(ctx, now)
	quotes := g.monitor.Observe(ctx, now)
	for _, result := range results {
		if !g.shouldLog(result, now) {
			continue
		}
		if err := json.NewEncoder(c.out).Encode(result); err != nil {
			c.logger.Error("monitor output unavailable")
			break
		}
	}
	c.mu.Lock()
	c.lastTick, c.results, c.watchQuotes = now, results, quotes
	c.mu.Unlock()
}

func (c *Controller) start(ctx context.Context, g *generation) {
	workerCtx, cancel := context.WithCancel(ctx)
	g.cancel, g.done = cancel, make(chan struct{})
	var workers sync.WaitGroup
	for _, runner := range g.runners {
		workers.Add(1)
		go func(runner FeedRunner) {
			defer workers.Done()
			if err := runner.Run(workerCtx); err != nil && workerCtx.Err() == nil {
				c.logger.Error("market stream stopped")
			}
		}(runner)
	}
	workers.Add(1)
	go func() {
		defer workers.Done()
		timer := time.NewTicker(g.cfg.PollInterval)
		defer timer.Stop()
		c.tick(workerCtx, g)
		for {
			select {
			case <-workerCtx.Done():
				return
			case <-timer.C:
				c.tick(workerCtx, g)
			}
		}
	}()
	if !g.cfg.DryRun {
		workers.Add(1)
		go func() {
			defer workers.Done()
			timer := time.NewTicker(time.Second)
			defer timer.Stop()
			for {
				select {
				case <-workerCtx.Done():
					return
				case <-timer.C:
					if err := g.monitor.Deliver(workerCtx, time.Now().UTC()); err != nil && workerCtx.Err() == nil {
						c.logger.Error("delivery queue processing failed")
					}
				}
			}
		}()
	}
	if c.extremeScanner != nil {
		workers.Add(1)
		go func() {
			defer workers.Done()
			_ = c.extremeScanner.Run(workerCtx)
		}()
	}
	go func() { workers.Wait(); close(g.done) }()
}

// Run blocks until ctx is canceled and releases all owned database resources.
func (c *Controller) Run(ctx context.Context) error {
	c.update.Lock()
	c.mu.Lock()
	if c.closed || c.running {
		c.mu.Unlock()
		c.update.Unlock()
		return errors.New("controller already running or stopped")
	}
	c.running = true
	c.root = ctx
	g := c.active
	c.mu.Unlock()
	var directoryWorkers sync.WaitGroup
	if d := c.spotDirectory; d != nil {
		directoryWorkers.Go(func() { d.Run(ctx, c.spotDirectoryEnabled, c.spotPolicyWake) })
	}
	if c.stockRadar != nil {
		directoryWorkers.Add(1)
		go func() {
			defer directoryWorkers.Done()
			if err := c.stockRadar.Run(ctx); err != nil && ctx.Err() == nil {
				c.logger.Error("stock radar stopped")
			}
		}()
		if c.marketCapPath != "" {
			directoryWorkers.Add(1)
			go func() {
				defer directoryWorkers.Done()
				c.stockRadar.RunMarketCaps(ctx, c.marketCapPath)
			}()
		}
	}
	c.start(ctx, g)
	c.update.Unlock()
	<-ctx.Done()
	c.update.Lock()
	defer c.update.Unlock()
	c.mu.RLock()
	g = c.active
	c.mu.RUnlock()
	g.cancel()
	<-g.done
	directoryWorkers.Wait()
	c.mu.Lock()
	c.running, c.closed = false, true
	g.close()
	c.mu.Unlock()
	return nil
}

// Apply validates providers and storage, quiesces old workers, fences pending
// notifications, invokes commit, then activates the replacement. commit must be
// atomic on error and must not reenter Run or Apply; it may call Status.
// Failed preparation leaves the active generation untouched. A failed commit
// resumes the old generation, but fenced notifications remain cancelled.
// No old/new polling or delivery workers overlap.
func (c *Controller) Apply(cfg config.Config, secrets map[string]string, commit func() error) error {
	c.update.Lock()
	defer c.update.Unlock()
	if c.closed {
		return errors.New("controller stopped")
	}
	if c.running && c.root.Err() != nil {
		return errors.New("controller stopping")
	}
	candidate, err := c.prepare(cfg, secrets)
	if err != nil {
		return err
	}
	old := c.active
	stockDBChanged := candidate.db != old.db
	// Both Apply branches call this with eventGate held, so a stock recorder
	// cannot commit between the history lookup and activation.
	loadStockCooldown := func() ([]model.Event, error) {
		if c.stockRadar == nil || (!stockDBChanged && config.StockExtremeConfig(candidate.cfg).Cooldown <= config.StockExtremeConfig(old.cfg).Cooldown) {
			return nil, nil
		}
		return stockEvents(candidate)
	}
	var extendedCooldownEvents []model.Event
	if candidate.db == old.db && scannerConfig(candidate.cfg).Cooldown > scannerConfig(old.cfg).Cooldown {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		extendedCooldownEvents, err = old.db.EventsSince(ctx, time.Now().Add(-scannerConfig(candidate.cfg).Cooldown))
		cancel()
		if err != nil {
			candidate.close()
			return errors.New("extreme cooldown restore failed")
		}
	}
	// Repeated scoped saves use the same commit path and leave ordinary
	// polling/delivery workers running, even if no effective values changed.
	if candidate.path == old.path && sameOrdinaryConfig(old.cfg, candidate.cfg) && reflect.DeepEqual(old.secrets, candidate.secrets) {
		defer candidate.close()
		c.eventGate.Lock()
		defer c.eventGate.Unlock()
		stockCooldown, err := loadStockCooldown()
		if err != nil {
			return err
		}
		fenceCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err = old.db.FenceNotifications(fenceCtx, invalidatedBy(old.cfg, candidate.cfg, old.secrets, candidate.secrets))
		cancel()
		if err != nil {
			return errors.New("unable to fence obsolete extreme notifications")
		}
		if commit != nil {
			if err := commit(); err != nil {
				return err
			}
		}
		c.mu.Lock()
		old.cfg.Extreme = candidate.cfg.Extreme
		old.cfg.StockExtreme = candidate.cfg.StockExtreme
		old.cfg.Templates = candidate.cfg.Templates
		if len(stockCooldown) != 0 {
			c.stockRadar.RestoreCooldowns(stockCooldown)
		}
		c.revision++
		c.mu.Unlock()
		c.extremeScanner.UpdateConfig(scannerConfig(candidate.cfg))
		c.extremeScanner.RestoreCooldowns(extendedCooldownEvents)
		c.wakeSpotDirectory()
		return nil
	}
	wasRunning := c.running
	if wasRunning {
		old.cancel()
		<-old.done
	}
	switched := false
	defer func() {
		if !switched {
			candidate.close()
			if wasRunning {
				c.start(c.root, old)
			}
		}
	}()
	c.eventGate.Lock()
	defer c.eventGate.Unlock()
	stockCooldown, err := loadStockCooldown()
	if err != nil {
		return err
	}
	// Only snapshots invalidated by changed rules, feed or destination are fenced.
	cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = old.db.FenceNotifications(cancelCtx, invalidatedBy(old.cfg, candidate.cfg, old.secrets, candidate.secrets))
	if err == nil && candidate.db != old.db {
		// This database's snapshots predate this generation; comparing the new
		// config to itself cannot establish their provenance. Never replay them.
		err = candidate.db.FenceNotifications(cancelCtx, func(model.Event) bool { return true })
	}
	cancel()
	if err != nil {
		return errors.New("unable to cancel obsolete notifications")
	}
	var replacement *extreme.Scanner
	if candidate.db != old.db {
		replacement = extreme.NewScanner(scannerConfig(candidate.cfg), c, c.logger)
		replacement.SetSpotDirectory(c.spotDirectory)
		spot, futures := c.extremeScanner.URLs()
		replacement.SetURLs(spot, futures)
		if err := restoreScanner(replacement, candidate.db, candidate.cfg); err != nil {
			return err
		}
	}
	if commit != nil {
		if err := commit(); err != nil {
			return err
		}
	}
	c.mu.Lock()
	if candidate.db == old.db {
		candidate.lock, old.lock = old.lock, nil
	}
	c.active = candidate
	c.revision++
	c.lastTick, c.results, c.watchQuotes = time.Time{}, nil, nil
	old.close()
	if replacement != nil {
		c.extremeScanner = replacement
	}
	c.extremeScanner.UpdateConfig(scannerConfig(candidate.cfg))
	c.extremeScanner.RestoreCooldowns(extendedCooldownEvents)
	if c.stockRadar != nil {
		if stockDBChanged {
			c.stockRadar.ReplaceCooldowns(stockCooldown)
		} else if len(stockCooldown) != 0 {
			c.stockRadar.RestoreCooldowns(stockCooldown)
		}
	}
	c.mu.Unlock()
	c.wakeSpotDirectory()
	switched = true
	if wasRunning {
		c.start(c.root, candidate)
	}
	return nil
}

// Status returns a detached JSON-safe view without configuration or secrets.
func (c *Controller) Status() any {
	var stockStatus *stockradar.StatusView
	for {
		c.mu.RLock()
		radar, revision, active := c.stockRadar, c.revision, c.active
		c.mu.RUnlock()
		if radar != nil {
			// Status invokes stockPolicy, which reads c.mu. Do not call it
			// under c.mu or acquire update: Apply's commit may call Status.
			view := radar.Status()
			stockStatus = &view
		}
		c.mu.RLock()
		if c.stockRadar == radar && c.revision == revision && c.active == active {
			break
		}
		c.mu.RUnlock()
		stockStatus = nil
	}
	defer c.mu.RUnlock()
	var stockWatchDisplay []stockradar.WatchDisplayItem
	if c.stockRadar != nil && c.active.cfg.EquitySource == stockradar.Market {
		symbols := []string{}
		for _, watch := range ConfigWatchlist(c.active.cfg) {
			if watch.Market == "alpaca" {
				symbols = append(symbols, watch.Symbol)
			}
		}
		// This exact projection has no config callbacks or side effects. Hold
		// c.mu through it so an applied watchlist cannot mix generations.
		stockWatchDisplay = c.stockRadar.DisplaySymbols(symbols)
	}
	stats := map[string]int{}
	var events []model.Event
	if !c.closed && c.active != nil && c.active.db != nil {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if value, err := c.active.db.Stats(ctx); err == nil {
			stats = value
		}
		if evts, err := c.active.db.RecentEvents(ctx, 50); err == nil {
			events = evts
		}
	}
	if events == nil {
		events = []model.Event{}
	}
	var extremeStatus any
	if c.extremeScanner != nil {
		extremeStatus = c.extremeScanner.Status()
	}
	return struct {
		Running           bool                          `json:"running"`
		DryRun            bool                          `json:"dry_run"`
		PollInterval      string                        `json:"poll_interval"`
		ConfigRevision    uint64                        `json:"config_revision"`
		LastTick          time.Time                     `json:"last_tick"`
		LastResults       []monitor.Result              `json:"last_results"`
		WatchQuotes       []monitor.Observation         `json:"watch_quotes"`
		Stats             map[string]int                `json:"stats"`
		RecentEvents      []model.Event                 `json:"recent_events"`
		ExtremeStatus     any                           `json:"extreme_status,omitempty"`
		StockStatus       *stockradar.StatusView        `json:"stock_extreme_status,omitempty"`
		StockWatchDisplay []stockradar.WatchDisplayItem `json:"stock_watch_display,omitempty"`
	}{c.running, c.active.cfg.DryRun, c.active.cfg.PollInterval.String(), c.revision, c.lastTick, append([]monitor.Result{}, c.results...), append([]monitor.Observation{}, c.watchQuotes...), stats, events, extremeStatus, stockStatus, stockWatchDisplay}
}
