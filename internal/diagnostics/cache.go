package diagnostics

import (
	"context"
	"sync"
	"time"
)

// Collector caches both successful and failed read-only snapshots for five seconds.
type Collector struct {
	mu       sync.Mutex
	cached   Snapshot
	source   string
	valid    bool
	telegram string
	now      func() time.Time
	read     func(context.Context, string, string, time.Time) Snapshot
}

func New(telegramPath string) *Collector {
	return &Collector{telegram: telegramPath, now: time.Now, read: collect}
}
func (c *Collector) Get(ctx context.Context, source string) Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	age := now.Sub(c.cached.CheckedAt)
	if c.valid && source == c.source && age >= 0 && age < 5*time.Second {
		return c.cached
	}
	bounded, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	c.cached = c.read(bounded, source, c.telegram, now)
	c.source = source
	c.valid = true
	return c.cached
}
