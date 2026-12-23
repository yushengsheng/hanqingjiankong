package diagnostics

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestCacheSingleFlightExpiryAndSourceChanges(t *testing.T) {
	for _, available := range []bool{true, false} {
		t.Run(map[bool]string{true: "success", false: "failure"}[available], func(t *testing.T) {
			now := time.Unix(1100, 0)
			var calls atomic.Int64
			c := New()
			c.now = func() time.Time { return now }
			c.read = func(ctx context.Context, source string, stamp time.Time) Snapshot {
				calls.Add(1)
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) > 2100*time.Millisecond {
					t.Error("collection context is unbounded")
				}
				return Snapshot{CheckedAt: stamp, Webhook: Storage{Available: available}}
			}
			var wg sync.WaitGroup
			for i := 0; i < 20; i++ {
				wg.Add(1)
				go func() { defer wg.Done(); c.Get(context.Background(), "source-a") }()
			}
			wg.Wait()
			if calls.Load() != 1 {
				t.Fatalf("cache did %d reads, want one", calls.Load())
			}
			now = now.Add(4 * time.Second)
			got := c.Get(context.Background(), "source-a")
			if !got.CheckedAt.Equal(time.Unix(1100, 0)) {
				t.Fatal("cache fabricated fresh checked_at")
			}
			now = now.Add(time.Second)
			c.Get(context.Background(), "source-a")
			if calls.Load() != 2 {
				t.Fatal("cache did not expire after five seconds")
			}
			c.Get(context.Background(), "source-b")
			if calls.Load() != 3 {
				t.Fatal("hot-reloaded source reused wrong cached DB")
			}
		})
	}
}

func TestCancelledReaderDoesNotPoisonCache(t *testing.T) {
	c := New()
	calls := 0
	ctx, cancel := context.WithCancel(t.Context())
	c.read = func(ctx context.Context, _ string, now time.Time) Snapshot {
		calls++
		if calls == 1 {
			cancel()
			<-ctx.Done()
			return Snapshot{CheckedAt: now}
		}
		return Snapshot{CheckedAt: now, Webhook: Storage{Available: true}}
	}
	c.Get(ctx, "a")
	if !c.Get(t.Context(), "a").Webhook.Available || calls != 2 {
		t.Fatal("cancelled read was cached as an outage")
	}
}
