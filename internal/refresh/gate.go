// Package refresh coordinates synchronous cache fills.
package refresh

import (
	"context"
	"sync"
)

// Gate lets a cancelled request leave while another reader is doing I/O.
// Like a mutex, its zero value is ready to use. It owns no cached data.
type Gate struct {
	once sync.Once
	slot chan struct{}
}

func (g *Gate) Acquire(ctx context.Context) error {
	g.once.Do(func() { g.slot = make(chan struct{}, 1) })
	select {
	case <-ctx.Done():
		return ctx.Err()
	case g.slot <- struct{}{}:
		if err := ctx.Err(); err != nil {
			g.Release()
			return err
		}
		return nil
	}
}

func (g *Gate) Release() { <-g.slot }
