package blackfriday

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

var beijing = time.FixedZone("UTC+8", 8*60*60)

const (
	maxBody       = 4 << 20
	maxCache      = 16 << 20
	cacheLifetime = 72 * time.Hour
)

type result struct {
	Success time.Time
	OK      bool
	Items   []Deal
}

type history struct {
	Checked time.Time
	Results map[string]result
}

type Service struct {
	path         string
	write        func(string, []byte) error
	client       *http.Client
	feeds        func(time.Time) []feed
	mu           sync.Mutex
	state        history
	refreshing   bool
	view         *Snapshot
	built, until time.Time
}

func New(path string, write func(string, []byte) error) *Service {
	s := &Service{
		path: path, write: write, feeds: dailyFeeds,
		client: &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(r *http.Request, via []*http.Request) error {
			// Only follow same-site redirects of the fixed feed addresses, never offer links.
			host := func(r *http.Request) string { return strings.TrimPrefix(r.URL.Hostname(), "www.") }
			if len(via) >= 4 || r.URL.Scheme != "https" || r.URL.User != nil || host(r) != host(via[0]) {
				return http.ErrUseLastResponse
			}
			return nil
		}},
	}
	if file, err := os.Open(path); err == nil {
		defer file.Close()
		if data, err := io.ReadAll(io.LimitReader(file, maxCache+1)); err == nil && len(data) <= maxCache {
			var saved history
			if json.Unmarshal(data, &saved) == nil && saved.Results != nil && !saved.Checked.After(time.Now()) {
				s.state = saved
			}
		}
	}
	return s
}

func dailyFeeds(now time.Time) []feed {
	feeds := []feed{{name: "生活404", url: "https://hei5.life404.cc/deals.json", parse: parseRadar}}
	feeds = append(feeds, vendorFeeds()...)
	feeds = append(feeds, aiFeeds()...)
	if now.Month() >= time.November || now.Month() == time.January {
		feeds = append(feeds, developerFeed(now))
	}
	return feeds
}

// Cold start and missed days catch up immediately. A restart on the same day
// must not issue another round of requests, even if a source was unavailable.
func nextCheck(now, checked time.Time) time.Time {
	now, checked = now.In(beijing), checked.In(beijing)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, beijing)
	today := start.Add(18 * time.Hour)
	if !checked.Before(start) {
		return today.AddDate(0, 0, 1)
	}
	if checked.Before(start.AddDate(0, 0, -1)) || !now.Before(today) {
		return now
	}
	return today
}

func (s *Service) Run(ctx context.Context) {
	for ctx.Err() == nil {
		now := time.Now()
		s.mu.Lock()
		next := nextCheck(now, s.state.Checked)
		s.mu.Unlock()
		timer := time.NewTimer(time.Until(next))
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
			s.refresh(ctx, time.Now().In(beijing))
		}
	}
}

func (s *Service) fetch(ctx context.Context, f feed, now time.Time) ([]Deal, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "MarketWatch-Offers/1.0 (daily public promotions)")
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New("source unavailable")
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil || len(body) > maxBody {
		return nil, errors.New("bad feed body")
	}
	deals, err := f.parse(body, now)
	if err != nil {
		return nil, err
	}
	valid := make([]Deal, 0, len(deals))
	for _, d := range deals {
		if d, ok := normalize(d, now); ok {
			d.Source = f.name
			valid = append(valid, d)
		}
	}
	if len(deals) > 0 && len(valid) == 0 {
		return nil, errors.New("invalid offers")
	}
	return valid, nil
}

func (s *Service) refresh(ctx context.Context, now time.Time) {
	s.mu.Lock()
	if s.refreshing {
		s.mu.Unlock()
		return
	}
	s.refreshing = true
	s.view = nil
	old := s.state
	if old.Checked.IsZero() {
		s.state.Results = make(map[string]result)
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.refreshing = false
		s.view = nil
		s.mu.Unlock()
	}()

	feeds := s.feeds(now)
	// This is a separate, bounded worker pool. Market and notification workers
	// never perform feed I/O or wait for this cache.
	jobs := make(chan int, len(feeds))
	for i := range feeds {
		jobs <- i
	}
	close(jobs)
	results := make([]result, len(feeds))
	var wg sync.WaitGroup
	for range min(3, len(feeds)) {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				f := feeds[i]
				deals, err := s.fetch(ctx, f, now)
				r := result{Success: now, OK: true, Items: deals}
				if err != nil {
					r = old.Results[f.name]
					r.OK = false
					if now.Sub(r.Success) >= cacheLifetime {
						r.Items = nil
					}
				}
				results[i] = r
				if old.Checked.IsZero() {
					// On first use publish each completed source without holding
					// the lock through any network or disk access.
					s.mu.Lock()
					s.state.Results[f.name] = r
					s.view = nil
					s.mu.Unlock()
				}
			}
		})
	}
	wg.Wait()
	if ctx.Err() != nil {
		return
	}
	state := history{Checked: now, Results: make(map[string]result, len(feeds))}
	for i, f := range feeds {
		state.Results[f.name] = results[i]
	}
	data, err := json.Marshal(state)
	if err != nil || len(data) > maxCache || s.write(s.path, data) != nil {
		slog.Warn("黑色星期五缓存写入失败，本次仅在内存更新")
	}
	s.mu.Lock()
	s.state = state
	s.view = nil
	s.mu.Unlock()
}

// Published returns a shared, read-only snapshot. Its identity changes whenever
// the published content can change, including partial results and time boundaries.
func (s *Service) Published() *Snapshot { return s.published(time.Now()) }

func (s *Service) published(now time.Time) *Snapshot {
	// Expiry follows wall time, including a clock adjustment backwards.
	now = now.In(beijing)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.view == nil || now.Before(s.built) || !now.Before(s.until) {
		view, until := s.buildView(now)
		s.view, s.built, s.until = &view, now, until
	}
	return s.view
}

func (s *Service) Snapshot() Snapshot { return s.snapshot(time.Now()) }

func (s *Service) snapshot(now time.Time) Snapshot {
	view := *s.published(now)
	view.Items = slices.Clone(view.Items)
	view.Sources = slices.Clone(view.Sources)
	return view
}

func (s *Service) buildView(now time.Time) (Snapshot, time.Time) {
	// Seasonal sources can change at midnight even with an unchanged file.
	until := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, beijing)
	expireAt := func(t time.Time) {
		if t.After(now) && t.Before(until) {
			until = t
		}
	}
	view := Snapshot{Refreshing: s.refreshing, Items: []Deal{}, Sources: []Source{}}
	if !s.state.Checked.IsZero() {
		view.Checked = s.state.Checked.Format(time.RFC3339)
	}
	var updated time.Time
	seen := map[string]bool{}
	feeds := s.feeds(now)
	// Prefer fresh official records to repeated, syndicated offers.
	priority := func(f feed) int {
		p := 0
		if !s.state.Results[f.name].OK {
			p += 2
		}
		if !f.official {
			p++
		}
		return p
	}
	slices.SortStableFunc(feeds, func(a, b feed) int { return priority(a) - priority(b) })
	for _, f := range feeds {
		r, found := s.state.Results[f.name]
		if !found {
			continue
		}
		available := now.Sub(r.Success) < cacheLifetime
		src := Source{Name: f.name, OK: r.OK && available}
		if r.Success.After(updated) {
			updated = r.Success
		}
		if available {
			expireAt(r.Success.Add(cacheLifetime))
			for _, d := range r.Items {
				end, valid := activeUntil(d, now)
				if !valid {
					continue
				}
				expireAt(end)
				if !src.OK {
					d.Kind = "待核实"
				}
				d.Official = f.official
				keys := dealKeys(d)
				if seen[keys[0]] || seen[keys[1]] {
					continue
				}
				seen[keys[0]], seen[keys[1]] = true, true
				view.Items = append(view.Items, d)
				src.Count++
			}
		}
		view.Sources = append(view.Sources, src)
	}
	if !updated.IsZero() {
		view.Updated = updated.Format(time.RFC3339)
		expireAt(updated.Add(36*time.Hour + time.Nanosecond))
	}
	view.Stale = updated.IsZero() || now.Sub(updated) > 36*time.Hour || updated.Before(s.state.Checked)
	return view, until
}
