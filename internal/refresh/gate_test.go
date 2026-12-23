package refresh

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestCancellationDoesNotStealOrLeakSlot(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var gate Gate
		if err := gate.Acquire(t.Context()); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		defer cancel()
		if err := gate.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("waiter ignored deadline")
		}
		gate.Release()
		if err := gate.Acquire(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal("expired request took a free slot")
		}
		if err := gate.Acquire(t.Context()); err != nil {
			t.Fatal(err)
		}
		gate.Release()
	})
}
