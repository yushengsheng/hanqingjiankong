package provider

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const requestTimeout = 10 * time.Second
const maxResponseBytes = 1 << 20

var errResponse = errors.New("invalid market provider response")

func noRedirectClient(client *http.Client) *http.Client {
	if client == nil {
		client = &http.Client{}
	}
	copy := *client
	if copy.Timeout <= 0 || copy.Timeout > requestTimeout {
		copy.Timeout = requestTimeout
	}
	copy.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	return &copy
}

func getJSON(ctx context.Context, client *http.Client, base, path string, query url.Values, headers http.Header, out any) error {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(base, "/")+path+"?"+query.Encode(), nil)
	if err != nil {
		return errors.New("invalid market request")
	}
	req.Header = headers.Clone()
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("market request failed: %w", ctx.Err())
		}
		return errors.New("market request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return statusError(resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("market response failed: %w", ctx.Err())
		}
		return errResponse
	}
	if len(body) > maxResponseBytes || json.Unmarshal(body, out) != nil {
		return errResponse
	}
	return nil
}

func validPrice(price float64) bool { return price > 0 && !math.IsNaN(price) && !math.IsInf(price, 0) }
func validTime(t time.Time) bool    { return t.After(time.Unix(0, 0)) && t.Year() <= 9999 }

func statusError(status int) error {
	switch status {
	case http.StatusUnauthorized:
		return fmt.Errorf("market provider authentication failed (HTTP %d)", status)
	case http.StatusForbidden:
		return fmt.Errorf("market provider permission denied (HTTP %d)", status)
	case http.StatusTooManyRequests:
		return fmt.Errorf("market provider rate limit exceeded (HTTP %d)", status)
	default:
		return fmt.Errorf("market provider request failed (HTTP %d)", status)
	}
}
