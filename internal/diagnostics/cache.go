package diagnostics

import (
	"context"
	"time"

	"marketwatch/internal/refresh"
)

// Collector caches both successful and failed read-only snapshots for five seconds.
type Collector struct {
	gate   refresh.Gate
	cached Snapshot
	source string
	valid  bool
	now    func() time.Time
	read   func(context.Context, string, time.Time) Snapshot
}

func New() *Collector {
	return &Collector{now: time.Now, read: collect}
}

func (c *Collector) Get(ctx context.Context, source string) Snapshot {
	if err := c.gate.Acquire(ctx); err != nil {
		return Snapshot{CheckedAt: c.now().UTC(), Webhook: unavailable(err), Telegram: unavailable(err)}
	}
	defer c.gate.Release()
	now := c.now()
	age := now.Sub(c.cached.CheckedAt)
	if c.valid && source == c.source && age >= 0 && age < 5*time.Second {
		return c.cached
	}
	bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	snapshot := c.read(bounded, source, now)
	// A disconnected reader is not evidence of an unavailable database.
	if ctx.Err() != nil {
		return snapshot
	}
	c.cached = snapshot
	c.source = source
	c.valid = true
	return c.cached
}
