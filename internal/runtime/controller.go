// Package runtime owns the hot-reloadable market monitor lifecycle.
package runtime

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"reflect"
	"sync"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/model"
	"marketwatch/internal/monitor"
)

// Controller owns its database lock from New until Run returns. Cancel Run's
// context to stop; a controller cannot be run again after it has stopped.
// Callers must not mutate configuration slices concurrently with New or Apply.
type Controller struct {
	update          sync.Mutex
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
	g, err := c.prepare(cfg, secrets)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := g.db.ResetTelegram(ctx, g.telegramRoute); err != nil {
		g.close()
		return nil, errors.New("unable to recover Telegram notifications")
	}
	c.active = g
	return c, nil
}

func (c *Controller) prepare(cfg config.Config, secrets map[string]string) (*generation, error) {
	if cfg.Markets == nil {
		return nil, errors.New("markets configuration required")
	}
	cfg, err := config.WithMarkets(cfg, *cfg.Markets)
	if err != nil {
		return nil, err
	}
	p, err := preparePlan(cfg, c.configPath, secrets)
	if err != nil {
		return nil, err
	}
	return p.open(c.active, c.logger)
}

func (c *Controller) tick(ctx context.Context, g *generation) {
	now := time.Now().UTC()
	results, quotes := g.monitor.Poll(ctx, now)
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
	g.startFeeds(workerCtx, &workers)
	workers.Go(func() {
		g.pollLoop(workerCtx, func() { c.tick(workerCtx, g) })
	})
	g.startDelivery(workerCtx, &workers, "delivery queue processing failed")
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
	// Editing templates or the default destination need not interrupt polling or delivery.
	keepWorkers := candidate.path == old.path && sameRuntimeConfig(old.cfg, candidate.cfg) && reflect.DeepEqual(old.secrets, candidate.secrets)
	restart := c.running && !keepWorkers
	if restart {
		old.cancel()
		<-old.done
	}
	switched := false
	defer func() {
		if !switched {
			candidate.close()
			if restart {
				c.start(c.root, old)
			}
		}
	}()
	// Only snapshots invalidated by changed rules, feed or destination are fenced.
	cancelCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	err = old.db.FenceNotifications(cancelCtx, invalidatedBy(old.cfg, candidate.cfg, old.secrets, candidate.secrets))
	if err == nil && candidate.path != old.path {
		// This database's snapshots predate this generation; comparing the new
		// config to itself cannot establish their provenance. Never replay them.
		err = candidate.db.FenceNotifications(cancelCtx, func(model.Event) bool { return true })
		if err == nil {
			err = old.db.ResetTelegram(cancelCtx, "")
		}
	}
	if err == nil && !keepWorkers {
		err = candidate.db.ResetTelegram(cancelCtx, candidate.telegramRoute)
	}
	cancel()
	if err != nil {
		return errors.New("unable to cancel obsolete notifications")
	}
	if commit != nil {
		if err := commit(); err != nil {
			return err
		}
	}
	c.mu.Lock()
	if keepWorkers {
		old.cfg.Templates = candidate.cfg.Templates
		old.cfg.DefaultWebhookID = candidate.cfg.DefaultWebhookID
		c.revision++
		c.mu.Unlock()
		return nil
	}
	if candidate.path == old.path {
		candidate.lock, old.lock = old.lock, nil
	}
	c.active = candidate
	c.revision++
	c.lastTick, c.results, c.watchQuotes = time.Time{}, nil, nil
	old.close()
	c.mu.Unlock()
	switched = true
	if restart {
		c.start(c.root, candidate)
	}
	return nil
}

// StockSession reads only the current generation's display stream.
func (c *Controller) StockSession(symbol string) model.StockSession {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !c.closed && c.active != nil {
		for _, runner := range c.active.runners {
			if stocks, ok := runner.(interface {
				StockSession(string) model.StockSession
			}); ok {
				return stocks.StockSession(symbol)
			}
		}
	}
	return model.StockSession{}
}

// Status returns a detached JSON-safe view without configuration or secrets.
func (c *Controller) Status(ctx context.Context) any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	stats := map[string]int{}
	var events []model.Event
	if !c.closed && c.active != nil && c.active.db != nil {
		ctx, cancel := context.WithTimeout(ctx, time.Second)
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
	return struct {
		Running        bool                  `json:"running"`
		DryRun         bool                  `json:"dry_run"`
		PollInterval   string                `json:"poll_interval"`
		ConfigRevision uint64                `json:"config_revision"`
		LastTick       time.Time             `json:"last_tick"`
		LastResults    []monitor.Result      `json:"last_results"`
		WatchQuotes    []monitor.Observation `json:"watch_quotes"`
		Stats          map[string]int        `json:"stats"`
		RecentEvents   []model.Event         `json:"recent_events"`
	}{c.running, c.active.cfg.DryRun, c.active.cfg.PollInterval.String(), c.revision, c.lastTick, append([]monitor.Result{}, c.results...), append([]monitor.Observation{}, c.watchQuotes...), stats, events}
}
