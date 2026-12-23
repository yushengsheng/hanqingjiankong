package runtime

import (
	"context"
	"sync"
	"time"
)

func (g *generation) startFeeds(ctx context.Context, workers *sync.WaitGroup) {
	for _, runner := range g.runners {
		workers.Go(func() {
			if err := runner.Run(ctx); err != nil && ctx.Err() == nil {
				g.logger.Error("market stream stopped")
			}
		})
	}
}

// Start polling immediately and preserve the cadence even when a poll is slow.
func (g *generation) pollLoop(ctx context.Context, tick func()) {
	timer := time.NewTicker(g.cfg.PollInterval)
	defer timer.Stop()
	tick()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			tick()
		}
	}
}

func (g *generation) startDelivery(ctx context.Context, workers *sync.WaitGroup, webhookError string) {
	if g.cfg.DryRun {
		return
	}
	workers.Go(func() {
		timer := time.NewTicker(time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if err := g.monitor.Deliver(ctx, time.Now().UTC()); err != nil && ctx.Err() == nil {
					g.logger.Error(webhookError)
				}
			}
		}
	})
	if g.sendTelegram == nil {
		return
	}
	workers.Go(func() {
		// Telegram pacing is measured from the end of each send.
		timer := time.NewTimer(time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if err := g.db.DeliverTelegram(ctx, g.telegramRoute, time.Now().UTC(), g.sendTelegram); err != nil && ctx.Err() == nil {
					g.logger.Error("Telegram delivery queue processing failed")
				}
				timer.Reset(time.Second)
			}
		}
	})
}
