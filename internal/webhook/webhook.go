// Package webhook delivers bounded, idempotency-tagged JSON alert events.
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"marketwatch/internal/model"
)

// Error describes a delivery failure without retaining remote URLs or bodies.
// Retryable classifies a transient failure; it does not authorize a retry.
// A timeout may occur after the receiver has accepted a telephone request.
type Error struct {
	Retryable  bool
	StatusCode int
	message    string
	canceled   bool
}

// Is preserves caller-cancellation identity without retaining unsafe URL errors.
func (e *Error) Is(target error) bool {
	return e.canceled && target == context.Canceled
}

func (e *Error) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("webhook: HTTP status %d", e.StatusCode)
	}
	return "webhook: " + e.message
}

// Retryable reports whether err (possibly wrapped) is a transient delivery error.
func Retryable(err error) bool {
	var deliveryErr *Error
	return errors.As(err, &deliveryErr) && deliveryErr != nil && deliveryErr.Retryable
}

// Sender performs one delivery attempt. Retry scheduling belongs to the caller.
type Sender struct {
	rawURL  string
	headers http.Header
	client  *http.Client
}

// New creates a webhook sender with a positive, finite request timeout.
// HTTPS is required; allowHTTP permits only literal loopback IPs for local tests.
// Configured headers cannot override identity, framing, or routing headers.
func New(rawURL string, headers map[string]string, timeout time.Duration, allowHTTP bool) (Sender, error) {
	if timeout <= 0 {
		return Sender{}, &Error{message: "timeout must be positive"}
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Host == "" || u.Hostname() == "" || u.Opaque != "" || u.User != nil || strings.Contains(rawURL, "#") {
		return Sender{}, &Error{message: "invalid URL"}
	}
	if _, err := url.QueryUnescape(u.RawQuery); err != nil {
		return Sender{}, &Error{message: "invalid URL query"}
	}
	if u.Scheme != "https" {
		ip := net.ParseIP(u.Hostname())
		if u.Scheme != "http" || !allowHTTP || ip == nil || !ip.IsLoopback() {
			return Sender{}, &Error{message: "HTTPS required (HTTP only for explicitly allowed loopback IPs)"}
		}
	}
	if strings.HasSuffix(u.Host, ":") {
		return Sender{}, &Error{message: "invalid URL port"}
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return Sender{}, &Error{message: "invalid URL port"}
		}
	}
	copied := make(http.Header, len(headers))
	for key, value := range headers {
		if !validHeaderName(key) || !validHeaderValue(value) {
			return Sender{}, &Error{message: "invalid header"}
		}
		canonical := http.CanonicalHeaderKey(key)
		switch canonical {
		case "Content-Type", "Idempotency-Key", "X-Market-Watch-Event-Id", "Host",
			"Content-Length", "Transfer-Encoding", "Connection", "Keep-Alive",
			"Proxy-Connection", "Te", "Trailer", "Upgrade", "Proxy-Authorization":
			return Sender{}, &Error{message: "reserved header"}
		}
		if _, exists := copied[canonical]; exists {
			return Sender{}, &Error{message: "duplicate header"}
		}
		copied.Set(key, value)
	}
	return Sender{rawURL: rawURL, headers: copied, client: &http.Client{
		Timeout:       timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func validHeaderName(name string) bool {
	if name == "" {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", rune(c)) {
			continue
		}
		return false
	}
	return true
}

func validHeaderValue(value string) bool {
	for i := 0; i < len(value); i++ {
		if value[i] < 32 && value[i] != '	' || value[i] == 127 {
			return false
		}
	}
	return true
}

// Send posts one unexpired JSON event with a stable idempotency key.
func (s Sender) Send(ctx context.Context, event model.Event) error {
	if s.client == nil {
		return &Error{message: "sender not initialized"}
	}
	if !event.ExpiresAt.After(time.Now()) {
		return &Error{message: "event expired or missing expiry"}
	}
	if event.ID == "" || strings.TrimSpace(event.ID) != event.ID || !validHeaderValue(event.ID) {
		return &Error{message: "invalid event ID"}
	}
	body, err := json.Marshal(event)
	if err != nil {
		return &Error{message: "invalid event JSON"}
	}
	if len(body) > 64<<10 {
		return &Error{message: "event JSON exceeds 64 KiB"}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.rawURL, bytes.NewReader(body))
	if err != nil {
		return &Error{message: "invalid request"}
	}
	// net/http otherwise treats Idempotency-Key plus a replayable body as
	// permission to replay a POST after a reused connection fails. Only the
	// caller may opt into another attempt after an ambiguous acceptance.
	req.GetBody = nil
	req.Header = s.headers.Clone()
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Idempotency-Key", event.ID)
	req.Header.Set("X-Market-Watch-Event-ID", event.ID)
	resp, err := s.client.Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			return &Error{message: "request canceled", canceled: true}
		}
		return &Error{message: "request failed (acceptance unknown)", Retryable: true}
	}
	defer resp.Body.Close()
	// A status is sufficient evidence of HTTP acceptance/rejection. Drain only
	// a bounded amount for reuse; never expose remote content or retry a 2xx
	// merely because its optional response body is truncated or stalls.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		status := resp.StatusCode
		return &Error{StatusCode: status, Retryable: status == 408 || status == 425 || status == 429 || status >= 500 && status <= 599}
	}
	return nil
}
