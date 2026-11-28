package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"marketwatch/internal/config"
)

func TestWebProvisionHasHashedAuthAndIPCertificate(t *testing.T) {
	dir := t.TempDir()
	auth := filepath.Join(dir, "auth.json")
	cert := filepath.Join(dir, "cert.pem")
	key := filepath.Join(dir, "key.pem")
	creds := filepath.Join(dir, "login.txt")
	if err := ProvisionWeb(auth, cert, key, creds, "45.255.133.86"); err != nil {
		t.Fatal(err)
	}
	a, err := os.ReadFile(auth)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(creds)
	if err != nil {
		t.Fatal(err)
	}
	var login map[string]string
	if err = json.Unmarshal(b, &login); err != nil {
		t.Fatal(err)
	}
	if login["password"] == "" || bytesContains(a, []byte(login["password"])) {
		t.Fatal("password stored unprotected in auth")
	}
	for _, path := range []string{auth, key, creds} {
		st, err := os.Stat(path)
		if err != nil || st.Mode().Perm() != 0600 {
			t.Fatalf("unsafe permissions %s", path)
		}
	}
	pair, err := tls.LoadX509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err = parsed.VerifyHostname("45.255.133.86"); err != nil {
		t.Fatal(err)
	}
	if err = ProvisionWeb(auth, cert, key, creds, "45.255.133.86"); err == nil {
		t.Fatal("must not silently reset existing credentials")
	}
}
func bytesContains(a, b []byte) bool { return strings.Contains(string(a), string(b)) }

// A blocked output writer is a real runtime worker that ignores cancellation.
// Releasing it is mandatory even on assertion failure so the repro leaks no workers.
type gatedOutput struct {
	entered chan struct{}
	release chan struct{}
	once    sync.Once
	unblock sync.Once
}

func (w *gatedOutput) Write(p []byte) (int, error) {
	w.once.Do(func() { close(w.entered) })
	<-w.release
	return len(p), nil
}
func (w *gatedOutput) Release() { w.unblock.Do(func() { close(w.release) }) }

type webLifecycleFixture struct {
	cfg                                        config.Config
	configPath, statePath, authPath, cert, key string
}

func lifecycleFixture(t *testing.T) webLifecycleFixture {
	t.Helper()
	dir := t.TempDir()
	feed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v3/aggTrades" {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"p": "100", "T": time.Now().UnixMilli()}})
			return
		}
		_ = json.NewEncoder(w).Encode([]any{})
	}))
	t.Cleanup(feed.Close)
	cfg, err := config.Parse([]byte("poll_interval: 1h\nrequest_timeout: 1s\ndry_run: true\ndatabase: state.db\nrules:\n  - id: btc\n    market: binance\n    symbol: BTCUSDT\n    window: 1m\n    direction: both\n    threshold_percent: 5\n"))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Binance.BaseURL = feed.URL
	f := webLifecycleFixture{cfg: cfg, configPath: filepath.Join(dir, "config.yaml"), statePath: filepath.Join(dir, "panel.json"), authPath: filepath.Join(dir, "auth.json"), cert: filepath.Join(dir, "cert.pem"), key: filepath.Join(dir, "key.pem")}
	if err := ProvisionWeb(f.authPath, f.cert, f.key, filepath.Join(dir, "login.json"), "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f webLifecycleFixture) run(ctx context.Context, out io.Writer) int {
	return serveWeb(ctx, f.cfg, nil, f.configPath, f.statePath, f.authPath, f.cert, f.key, "127.0.0.1:0", out, io.Discard)
}

func (f webLifecycleFixture) lockPath() string {
	return filepath.Join(filepath.Dir(f.configPath), f.cfg.Database) + ".dry-run.lock"
}

func databaseLockAvailable(path string) bool {
	lock, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return false
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return false
	}
	_ = syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	return true
}

func startBlockedWeb(t *testing.T) (webLifecycleFixture, *gatedOutput, context.CancelFunc, <-chan struct{}, *int) {
	t.Helper()
	f := lifecycleFixture(t)
	writer := &gatedOutput{entered: make(chan struct{}), release: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	code := -1
	go func() {
		code = f.run(ctx, writer)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		writer.Release()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			t.Error("web lifecycle did not return after releasing blocked output")
		}
		deadline := time.Now().Add(3 * time.Second)
		for !databaseLockAvailable(f.lockPath()) {
			if time.Now().After(deadline) {
				t.Error("runtime cleanup still owns database lock after releasing output")
				break
			}
			time.Sleep(time.Millisecond)
		}
	})
	select {
	case <-writer.entered:
	case <-done:
		t.Fatalf("web stopped before real runtime output, code %d", code)
	case <-time.After(3 * time.Second):
		t.Fatal("runtime did not reach blocked output")
	}
	return f, writer, cancel, done, &code
}

func TestWebInitializationFailureReleasesDatabaseLock(t *testing.T) {
	for _, stage := range []string{"panel", "listener"} {
		t.Run(stage, func(t *testing.T) {
			f := lifecycleFixture(t)
			listen := "127.0.0.1:0"
			if stage == "panel" {
				// Syntactically valid auth JSON reaches webpanel.New and fails validation.
				if err := os.WriteFile(f.authPath, []byte("{}"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				occupied, err := net.Listen("tcp", listen)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = occupied.Close() })
				listen = occupied.Addr().String()
			}
			if code := serveWeb(context.Background(), f.cfg, nil, f.configPath, f.statePath, f.authPath, f.cert, f.key, listen, io.Discard, io.Discard); code != 1 {
				t.Fatalf("initialization failure code %d", code)
			}
			if !databaseLockAvailable(f.lockPath()) {
				t.Fatalf("%s initialization failure leaked the runtime database lock", stage)
			}
		})
	}
}

func TestWebShutdownWaitsForServerCompletionAfterRuntime(t *testing.T) {
	controllerDone := make(chan error, 1)
	serverDone := make(chan error, 1)
	controllerDone <- nil
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	finished := make(chan error, 1)
	go func() { finished <- shutdownWeb(ctx, &http.Server{}, controllerDone, serverDone) }()
	defer close(serverDone)
	select {
	case err := <-finished:
		t.Fatalf("shutdown returned before server completion: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	serverDone <- http.ErrServerClosed
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("shutdown did not observe server completion")
	}
}

func TestWebShutdownPreservesComponentErrors(t *testing.T) {
	for _, component := range []string{"controller", "server"} {
		t.Run(component, func(t *testing.T) {
			controllerDone := make(chan error, 1)
			serverDone := make(chan error, 1)
			var controllerErr error
			serverErr := http.ErrServerClosed
			if component == "controller" {
				controllerErr = io.ErrClosedPipe
			} else {
				serverErr = io.ErrClosedPipe
			}
			controllerDone <- controllerErr
			serverDone <- serverErr
			if err := shutdownWeb(context.Background(), &http.Server{}, controllerDone, serverDone); !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("lost %s completion error: %v", component, err)
			}
		})
	}
}

func TestWebShutdownReportsHTTPDrainDeadline(t *testing.T) {
	entered := make(chan struct{})
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); server.Close() })
	requestDone := make(chan struct{})
	go func() {
		defer close(requestDone)
		response, err := server.Client().Get(server.URL)
		if err == nil {
			_ = response.Body.Close()
		}
	}()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("HTTP fixture did not reach active handler")
	}
	// Serve can already have stopped accepting while an existing handler is busy.
	// No component completion may hide a failed HTTP request drain.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := shutdownWeb(ctx, server.Config, nil, nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("HTTP drain deadline error = %v", err)
	}
	select {
	case <-requestDone:
	case <-time.After(time.Second):
		t.Fatal("HTTP connections were not force-closed after drain deadline")
	}
}

func TestWebShutdownDeadlineReportsBlockedRuntime(t *testing.T) {
	f, _, cancel, done, code := startBlockedWeb(t)
	started := time.Now()
	cancel()
	select {
	case <-done:
		if *code != 1 {
			t.Fatalf("shutdown deadline returned code %d with runtime still blocked", *code)
		}
		if elapsed := time.Since(started); elapsed < 14*time.Second {
			t.Fatalf("shutdown did not allow its cleanup deadline: %s", elapsed)
		}
	case <-time.After(18 * time.Second):
		t.Fatal("shutdown did not enforce bounded cleanup deadline")
	}
	if databaseLockAvailable(f.lockPath()) {
		t.Fatal("shutdown released the database underneath a blocked runtime worker")
	}
}

func TestWebShutdownWaitsForBlockedRuntimeCleanup(t *testing.T) {
	f, writer, cancel, done, code := startBlockedWeb(t)
	if databaseLockAvailable(f.lockPath()) {
		t.Fatal("fixture did not hold the real runtime database lock")
	}
	cancel()
	select {
	case <-done:
		t.Fatalf("shutdown returned code %d while runtime output was blocked (database lock available=%t)", *code, databaseLockAvailable(f.lockPath()))
	case <-time.After(200 * time.Millisecond):
	}
	writer.Release()
	select {
	case <-done:
		if *code != 0 {
			t.Fatalf("clean shutdown code %d", *code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not finish after runtime cleanup unblocked")
	}
	if !databaseLockAvailable(f.lockPath()) {
		t.Fatal("successful shutdown returned before runtime released database lock")
	}
}
