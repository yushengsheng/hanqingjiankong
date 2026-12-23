package app

import (
	"context"
	"io"
	"testing"
	"time"
)

func TestBehindProxyModeWorksWithoutApplicationCertificate(t *testing.T) {
	f := lifecycleFixture(t)
	writer := &gatedOutput{entered: make(chan struct{}), release: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer writer.Release()
	done := make(chan int, 1)
	go func() {
		done <- serveWeb(ctx, f.cfg, nil, f.configPath, f.statePath, f.authPath, "", "", "127.0.0.1:0", writer, io.Discard, true, f.authPath+".setup")
	}()
	select {
	case code := <-done:
		t.Fatalf("proxy app exited before polling: %d", code)
	case <-writer.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("proxy app failed to start")
	}
	cancel()
	writer.Release()
	select {
	case code := <-done:
		if code != 0 {
			t.Fatalf("shutdown code %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown blocked")
	}
	if !databaseLockAvailable(f.lockPath()) {
		t.Fatal("database lock leaked")
	}
}
func TestBehindProxyModeRejectsPublicBind(t *testing.T) {
	f := lifecycleFixture(t)
	if code := serveWeb(context.Background(), f.cfg, nil, f.configPath, f.statePath, f.authPath, "", "", "0.0.0.0:0", io.Discard, io.Discard, true, f.authPath+".setup"); code != 2 {
		t.Fatalf("public plain HTTP bind must be rejected: %d", code)
	}
}
