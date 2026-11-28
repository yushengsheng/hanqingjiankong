package runtime

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/config"
	"marketwatch/internal/extreme"
)

type spotFixtureTransport func(*http.Request) (*http.Response, error)

func (f spotFixtureTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestSpotDirectoryRuntimeExplicitStartSurvivesApply(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	arrived := make(chan struct{}, 2)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- struct{}{}
		select {
		case <-release:
			_, _ = fmt.Fprint(w, `{"symbols":[{"symbol":"ETHBTC","baseAsset":"ETH","quoteAsset":"BTC","status":"TRADING","isSpotTradingAllowed":true}]}`)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	d := extreme.NewSpotDirectory(&http.Client{Transport: spotFixtureTransport(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
		return srv.Client().Transport.RoundTrip(r)
	})})
	if err := c.EnableSpotDirectory(d); err != nil {
		t.Fatal(err)
	}
	if p := c.SpotSymbols("", 0, 50); p.Total != 0 || p.Items == nil {
		t.Fatalf("first read should be empty and inert: %+v", p)
	}
	select {
	case <-arrived:
		t.Fatal("not running: directory fetched on setup/read")
	default:
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); _ = c.Run(ctx) }()
	defer func() {
		cancel()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			t.Error("controller did not shut down")
		}
	}()
	select {
	case <-arrived:
	case <-time.After(2 * time.Second):
		t.Fatal("controller did not start spot directory metadata worker")
	}
	if p := c.SpotSymbols("ETH", 0, 50); p.Total != 0 || p.Items == nil {
		t.Fatalf("in-flight I/O changed empty snapshot: %+v", p)
	}
	// Changing databases replaces the extreme scanner; it must not replace
	// the display directory or start a second metadata worker.
	cfg.Database = filepath.Join(t.TempDir(), "replacement.db")
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	close(release)
	deadline := time.NewTimer(2 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if p := c.SpotSymbols("", 0, 50); p.Total == 1 && p.Items[0].Symbol == "ETHBTC" && p.CatalogGeneration == 1 {
			break
		}
		select {
		case <-arrived:
			t.Fatal("Apply or GET made a second metadata request")
		case <-ticker.C:
		case <-deadline.C:
			t.Fatal("successful metadata never became visible across Apply")
		}
	}
}

func TestSpotDirectoryRuntimeDisabledStartDoesNotFetch(t *testing.T) {
	c, cfg, secrets := reviewController(t, "ordinary")
	ext := config.DefaultExtremeConfig()
	ext.Enabled = false
	cfg.Extreme = &ext
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	d := extreme.NewSpotDirectory(&http.Client{Transport: spotFixtureTransport(func(*http.Request) (*http.Response, error) {
		t.Error("disabled extreme startup issued a metadata request")
		return nil, fmt.Errorf("disabled")
	})})
	if err := c.EnableSpotDirectory(d); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if err := c.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if p := c.SpotSymbols("", 0, 50); p.Total != 0 || p.Items == nil || p.CatalogError != "" {
		t.Fatalf("disabled startup fabricated catalog state: %+v", p)
	}
}

func TestSpotDirectoryRuntimeCancelsBlockedMetadata(t *testing.T) {
	c, _, _ := reviewController(t, "ordinary")
	started := make(chan struct{})
	stopped := make(chan struct{})
	d := extreme.NewSpotDirectory(&http.Client{Transport: spotFixtureTransport(func(req *http.Request) (*http.Response, error) {
		close(started)
		<-req.Context().Done()
		close(stopped)
		return nil, req.Context().Err()
	})})
	if err := c.EnableSpotDirectory(d); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- c.Run(ctx) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("request did not reach the fixture")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("metadata request blocked shutdown")
	}
	select {
	case <-stopped:
	default:
		t.Fatal("Run returned before its metadata worker shut down")
	}
	if p := c.SpotSymbols("", 0, 50); p.CatalogError != "" {
		t.Fatalf("expected cancellation to leave metadata status unchanged: %+v", p)
	}
}
