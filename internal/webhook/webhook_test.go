package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func validEvent() model.Event {
	now := time.Now().UTC()
	return model.Event{
		ID: "event-123", RuleID: "rule-1", Market: "crypto", Symbol: "BTCUSDT",
		Feed: "binance", Direction: "up", Window: "5m", Threshold: 3,
		Change: 4, Price: 104, AnchorPrice: 100,
		AnchorTime: now.Add(-5 * time.Minute), QuoteTime: now,
		CreatedAt: now, ExpiresAt: now.Add(time.Minute),
	}
}

func TestSendPostsJSONWithStableHeaders(t *testing.T) {
	event := validEvent()
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodPost {
			t.Errorf("method = %q, want POST", r.Method)
		}
		for key, want := range map[string]string{
			"Content-Type": "application/json", "Idempotency-Key": event.ID,
			"X-Market-Watch-Event-ID": event.ID, "Authorization": "Bearer test-secret",
			"X-Custom": "test-value",
		} {
			if got := r.Header.Get(key); got != want {
				t.Errorf("%s = %q, want %q", key, got, want)
			}
		}
		var got model.Event
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Errorf("decode event: %v", err)
		} else if !reflect.DeepEqual(got, event) {
			t.Errorf("event = %#v, want %#v", got, event)
		}
		if r.URL.Query().Get("token") != "query-secret" {
			t.Error("configured query token was not sent")
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, "accepted")
	}))
	defer server.Close()

	headers := map[string]string{"Authorization": "Bearer test-secret", "X-Custom": "test-value"}
	sender, err := New(server.URL+"/hook?token=query-secret", headers, time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := sender.Send(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("requests = %d, want 2", got)
	}
}

func TestSendClassifiesStatusWithoutLeakingResponse(t *testing.T) {
	for _, status := range []int{200, 204, 299, 300, 301, 303, 307, 400, 401, 403, 404, 408, 409, 422, 425, 429, 500, 503, 599, 600, 999} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, "server-secret-response")
			}))
			defer server.Close()
			sender, err := New(server.URL+"/?token=query-secret", nil, time.Second, true)
			if err != nil {
				t.Fatal(err)
			}
			err = sender.Send(context.Background(), validEvent())
			if status >= 200 && status < 300 {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil {
				t.Fatal("non-2xx delivery succeeded")
			}
			wantRetry := status == 408 || status == 425 || status == 429 || status >= 500 && status <= 599
			if got := Retryable(fmt.Errorf("delivery: %w", err)); got != wantRetry {
				t.Errorf("Retryable = %v, want %v", got, wantRetry)
			}
			var deliveryErr *Error
			if !errors.As(err, &deliveryErr) || deliveryErr.StatusCode != status || deliveryErr.Retryable != wantRetry {
				t.Errorf("error = %#v, want safe *Error with status %d and retry=%v", err, status, wantRetry)
			}
			assertSafeError(t, err, server.URL, "query-secret", "server-secret-response")
		})
	}
	if Retryable(nil) || Retryable(errors.New("ordinary error")) {
		t.Error("non-delivery errors must not be retryable")
	}
}

func TestNewRejectsUnsafeConfiguration(t *testing.T) {
	for name, rawURL := range map[string]string{
		"empty": "", "relative": "/hook", "scheme-relative": "//example.test/hook",
		"malformed": "https://%zz/hook", "invalid-query-escape": "https://example.test/?token=%zz",
		"missing-host": "https:///hook", "opaque": "https:opaque-secret", "other-scheme": "ftp://example.test/hook",
		"userinfo": "https://user:user-secret@example.test/hook", "fragment": "https://example.test/hook#fragment-secret",
		"invalid-port": "https://example.test:port/hook", "out-of-range-port": "https://example.test:65536/hook",
		"zero-port": "https://example.test:0/hook", "empty-port": "https://example.test:/hook",
		"plaintext-default": "http://127.0.0.1/hook", "control": "https://example.test/\r\nquery-secret",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := New(rawURL, nil, time.Second, false)
			assertSafeError(t, err, rawURL, "user-secret", "opaque-secret", "fragment-secret", "query-secret")
			if Retryable(err) {
				t.Fatal("invalid configuration is retryable")
			}
		})
	}
	for _, rawURL := range []string{"http://example.test/hook", "http://192.168.1.1/hook", "http://0.0.0.0/hook", "http://[::]/hook"} {
		if _, err := New(rawURL, nil, time.Second, true); err == nil {
			t.Errorf("HTTP must be restricted to explicitly allowed loopback: %q", rawURL)
		}
	}
	for _, timeout := range []time.Duration{0, -time.Second} {
		if _, err := New("https://example.test", nil, timeout, false); err == nil {
			t.Errorf("timeout %s must be rejected", timeout)
		}
	}
	for _, rawURL := range []string{"https://example.test/hook?token=secret", "https://127.0.0.1:443/hook", "https://[::1]/hook"} {
		if _, err := New(rawURL, nil, time.Second, false); err != nil {
			t.Errorf("valid HTTPS URL rejected: %v", err)
		}
	}
	for _, rawURL := range []string{"http://127.0.0.1/hook", "http://[::1]/hook"} {
		if _, err := New(rawURL, nil, time.Second, true); err != nil {
			t.Errorf("explicit loopback HTTP rejected: %v", err)
		}
	}
}

func TestNewRejectsUnsafeHeaders(t *testing.T) {
	for name, headers := range map[string]map[string]string{
		"content-type":      {"cOnTeNt-TyPe": "text/plain"},
		"idempotency":       {"IDEMPOTENCY-KEY": "forged"},
		"event-id":          {"x-market-watch-event-id": "forged"},
		"host":              {"Host": "attacker.test"},
		"content-length":    {"Content-Length": "0"},
		"transfer-encoding": {"Transfer-Encoding": "chunked"},
		"connection":        {"Connection": "x-secret"},
		"empty-name":        {"": "test-secret"},
		"invalid-name":      {"bad name": "test-secret"},
		"name-crlf":         {"X-Test\r\nInjected": "test-secret"},
		"value-crlf":        {"X-Test": "test-secret\r\nInjected: yes"},
		"value-control":     {"X-Test": "test-secret\x00"},
		"value-del":         {"X-Test": "test-secret\x7f"},
		"duplicate-case":    {"X-Test": "test-secret", "x-test": "test-secret"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := New("https://example.test/hook?token=query-secret", headers, time.Second, false)
			assertSafeError(t, err, "test-secret", "query-secret", "attacker.test")
			if Retryable(err) {
				t.Fatal("invalid headers are retryable")
			}
		})
	}
}

func TestSendRefusesRedirectWithoutLeakingSecrets(t *testing.T) {
	for _, status := range []int{301, 302, 303, 307, 308} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			var redirected atomic.Int32
			target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				redirected.Add(1)
				w.WriteHeader(http.StatusNoContent)
			}))
			defer target.Close()
			source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, strings.Replace(target.URL, "127.0.0.1", "localhost", 1)+"/?token=redirect-secret", status)
			}))
			defer source.Close()
			sender, err := New(source.URL+"/?token=query-secret", map[string]string{"Authorization": "Bearer auth-secret", "X-Secret": "header-secret"}, time.Second, true)
			if err != nil {
				t.Fatal(err)
			}
			err = sender.Send(context.Background(), validEvent())
			if got := redirected.Load(); got != 0 {
				t.Errorf("redirect target received %d requests (secrets may have leaked)", got)
			}
			assertSafeError(t, err, source.URL, target.URL, "query-secret", "redirect-secret", "auth-secret", "header-secret")
			var deliveryErr *Error
			if Retryable(err) || !errors.As(err, &deliveryErr) || deliveryErr.StatusCode != status {
				t.Errorf("redirect error = %v; want permanent status %d", err, status)
			}
		})
	}
}

func TestSendReturnsSafeTransientNetworkErrors(t *testing.T) {
	t.Run("timeout", func(t *testing.T) {
		var requests atomic.Int32
		release := make(chan struct{})
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			requests.Add(1)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}))
		defer server.Close()
		defer close(release)
		sender, err := New(server.URL+"/?token=timeout-secret", nil, 40*time.Millisecond, true)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		err = sender.Send(context.Background(), validEvent())
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("timeout took %s", elapsed)
		}
		assertSafeError(t, err, server.URL, "timeout-secret")
		if !Retryable(err) {
			t.Fatalf("timeout must be classified transient: %v", err)
		}
		if got := requests.Load(); got != 1 {
			t.Errorf("requests = %d, want one attempt", got)
		}
	})
	t.Run("connection-refused", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		endpoint := server.URL
		server.Close()
		sender, err := New(endpoint+"/?token=network-secret", nil, time.Second, true)
		if err != nil {
			t.Fatal(err)
		}
		err = sender.Send(context.Background(), validEvent())
		assertSafeError(t, err, endpoint, "network-secret")
		if !Retryable(err) {
			t.Fatalf("network error must be classified transient: %v", err)
		}
	})
}

func TestSendHonorsCanceledContext(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	sender, err := New(server.URL+"/?token=context-secret", nil, time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err = sender.Send(ctx, validEvent())
	assertSafeError(t, err, server.URL, "context-secret")
	if Retryable(err) {
		t.Fatal("caller cancellation must not request retries")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancellation identity lost: %v", err)
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("canceled context sent %d requests", got)
	}
}

func TestSendRejectsInvalidEventsBeforeNetwork(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	defer server.Close()
	sender, err := New(server.URL+"/?token=query-secret", nil, time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*model.Event){
		"expired":        func(e *model.Event) { e.ExpiresAt = time.Now().Add(-time.Second) },
		"missing-expiry": func(e *model.Event) { e.ExpiresAt = time.Time{} },
		"missing-id":     func(e *model.Event) { e.ID = "" },
		"injected-id":    func(e *model.Event) { e.ID = "event-secret\r\nInjected: yes" },
		"whitespace-id":  func(e *model.Event) { e.ID = " event-secret " },
		"control-id":     func(e *model.Event) { e.ID = "event-secret\x00" },
		"unencodable":    func(e *model.Event) { e.Price = math.NaN() },
	} {
		t.Run(name, func(t *testing.T) {
			event := validEvent()
			mutate(&event)
			err := sender.Send(context.Background(), event)
			assertSafeError(t, err, server.URL, "query-secret", "event-secret")
			if Retryable(err) {
				t.Errorf("invalid event must not be retryable: %v", err)
			}
		})
	}
	if got := requests.Load(); got != 0 {
		t.Errorf("invalid events caused %d network requests", got)
	}
}

func TestSendRejectsOversizedJSON(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		body, _ := io.ReadAll(r.Body)
		if len(body) > 64<<10 {
			t.Errorf("sent %d bytes, maximum is 65536", len(body))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	sender, err := New(server.URL, nil, time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	event := validEvent()
	original, err := json.Marshal(event)
	if err != nil {
		t.Fatal(err)
	}
	event.Symbol = strings.Repeat("a", (64<<10)-len(original)+len(event.Symbol))
	body, _ := json.Marshal(event)
	if len(body) != 64<<10 {
		t.Fatalf("boundary fixture = %d bytes", len(body))
	}
	if err := sender.Send(context.Background(), event); err != nil {
		t.Fatalf("64KiB rejected: %v", err)
	}
	event.Symbol += "a"
	err = sender.Send(context.Background(), event)
	assertSafeError(t, err, server.URL)
	if Retryable(err) {
		t.Fatal("oversized event is retryable")
	}
	if got := requests.Load(); got != 1 {
		t.Errorf("requests = %d, want boundary event only", got)
	}
}

func TestSendConsumesResponseWithinBound(t *testing.T) {
	for _, status := range []int{http.StatusAccepted, http.StatusServiceUnavailable} {
		t.Run(fmt.Sprint(status), func(t *testing.T) {
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, strings.Repeat("x", 64<<10))
				w.(http.Flusher).Flush()
				select {
				case <-release:
				case <-r.Context().Done():
				}
			}))
			defer server.Close()
			defer close(release)
			sender, err := New(server.URL+"/?token=body-secret", nil, time.Second, true)
			if err != nil {
				t.Fatal(err)
			}
			var body *countingBody
			transport := http.DefaultTransport.(*http.Transport).Clone()
			defer transport.CloseIdleConnections()
			sender.client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				resp, err := transport.RoundTrip(r)
				if err == nil {
					body = &countingBody{ReadCloser: resp.Body}
					resp.Body = body
				}
				return resp, err
			})
			start := time.Now()
			err = sender.Send(context.Background(), validEvent())
			if status == http.StatusAccepted && err != nil {
				t.Fatal(err)
			}
			if status == http.StatusServiceUnavailable && !Retryable(err) {
				t.Fatalf("status classification lost: %v", err)
			}
			if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
				t.Errorf("read past bounded response: %s", elapsed)
			}
			if body == nil || body.read != 64<<10 || !body.closed {
				t.Errorf("response body = %#v; want exactly 64KiB consumed and closed", body)
			}
		})
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type countingBody struct {
	io.ReadCloser
	read   int
	closed bool
}

func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.read += n
	return n, err
}

func (b *countingBody) Close() error {
	b.closed = true
	return b.ReadCloser.Close()
}

func TestSendDoesNotAutomaticallyRetryAmbiguousPOST(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		if requests.Add(1) == 2 {
			// The receiver consumed the second event but disconnected before
			// acknowledging it, as a phone-job service may do after acceptance.
			conn, _, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Errorf("hijack: %v", err)
				return
			}
			_ = conn.Close()
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer server.Close()
	sender, err := New(server.URL+"/?token=retry-secret", nil, time.Second, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := sender.Send(context.Background(), validEvent()); err != nil {
		t.Fatal(err)
	}
	err = sender.Send(context.Background(), validEvent())
	assertSafeError(t, err, server.URL, "retry-secret")
	if !Retryable(err) {
		t.Errorf("ambiguous network failure not classified: %v", err)
	}
	if got := requests.Load(); got != 2 {
		t.Errorf("requests = %d, want exactly one POST per Send", got)
	}
}

func TestNewRejectsMalformedAuthority(t *testing.T) {
	for _, rawURL := range []string{
		"https://[not-an-ip]/hook?token=secret", "https://example.test:80:443/hook?token=secret",
		"https://::1/hook?token=secret", "https://[::1]suffix/hook?token=secret",
	} {
		_, err := New(rawURL, nil, time.Second, false)
		assertSafeError(t, err, rawURL, "secret")
	}
}

func TestNewRejectsHopByHopHeaders(t *testing.T) {
	for _, key := range []string{"Keep-Alive", "Proxy-Connection", "Te", "Trailer", "Upgrade", "Proxy-Authorization"} {
		_, err := New("https://example.test", map[string]string{key: "header-secret"}, time.Second, false)
		assertSafeError(t, err, "header-secret")
	}
}

func TestZeroSenderReturnsPermanentSafeError(t *testing.T) {
	var sender Sender
	err := sender.Send(context.Background(), validEvent())
	if err == nil || Retryable(err) {
		t.Fatalf("zero sender must fail permanently: %v", err)
	}
}

func assertSafeError(t *testing.T, err error, secrets ...string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected error")
	}
	for _, secret := range secrets {
		if secret == "" {
			continue
		}
		for current := err; current != nil; current = errors.Unwrap(current) {
			if strings.Contains(current.Error(), secret) || strings.Contains(fmt.Sprintf("%+v %#v", current, current), secret) {
				t.Fatalf("error leaks secret %q: %v", secret, current)
			}
		}
	}
}
