package equation

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const apiOrigin = "https://api.eqn.news/public/v1"
const maxBody = 1 << 20
const pageSize = 50

var errSchema = errors.New("上游数据格式异常")
var errRate = errors.New("上游请求受限，等待重试")

func newClient() *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.MaxIdleConns = 2
	transport.MaxIdleConnsPerHost = 2
	return &http.Client{Transport: transport, Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
func (s *Service) request(ctx context.Context, path, etag string) (int, string, []byte, error) {
	// Only internally constructed paths are accepted. No upstream link is fetched.
	if !strings.HasPrefix(path, "/news") || strings.Contains(path, "://") {
		return 0, "", nil, errSchema
	}
	now := s.now()
	due := s.nextRequest
	var retry string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='retry_at'`).Scan(&retry)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil, err
	}
	if t, e := time.Parse(time.RFC3339Nano, retry); e == nil && t.After(due) {
		due = t
	}
	if due.After(now) {
		if err = s.wait(ctx, due.Sub(now)); err != nil {
			return 0, "", nil, err
		}
	}
	s.nextRequest = s.now().Add(time.Second)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, apiOrigin+path, nil)
	if err != nil {
		return 0, "", nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "market-watch/equation-display-only")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, "", nil, ctx.Err()
		}
		return 0, "", nil, s.backoff(ctx, "")
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return resp.StatusCode, "", nil, s.backoff(ctx, resp.Header.Get("Retry-After"))
	}
	if resp.StatusCode == http.StatusNotModified {
		s.failures = 0
		return resp.StatusCode, "", nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return resp.StatusCode, "", nil, errors.New("上游响应暂不可用")
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return 0, "", nil, s.backoff(ctx, "")
	}
	if len(b) > maxBody {
		return 0, "", nil, errSchema
	}
	s.failures = 0
	tag := resp.Header.Get("ETag")
	if len(tag) > 512 {
		tag = ""
	}
	return resp.StatusCode, tag, b, nil
}
func (s *Service) backoff(ctx context.Context, retry string) error {
	s.failures++
	shift := min(s.failures, 6)
	until := s.now().Add(time.Duration(1<<shift)*time.Second + time.Duration(rand.IntN(501))*time.Millisecond)
	if n, err := strconv.ParseInt(retry, 10, 64); err == nil && n >= 0 {
		// Clamp to the largest safely representable duration, not an earlier retry.
		maxSeconds := int64((1<<63 - 1) / int64(time.Second))
		if n > maxSeconds {
			n = maxSeconds
		}
		t := s.now().Add(time.Duration(n) * time.Second)
		if t.After(until) {
			until = t
		}
	} else if t, err := http.ParseTime(retry); err == nil && t.After(until) {
		until = t
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO meta(key,value) VALUES('retry_at',?) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, until.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	return errRate
}
func decodePage(b []byte) (page, error) {
	return decodePageReader(bytes.NewReader(b))
}
func decodePageReader(r io.Reader) (page, error) {
	p := page{Items: []wireEvent{}}
	d := json.NewDecoder(r)
	d.UseNumber()
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return p, errSchema
	}
	found := false
	keys := map[string]bool{}
	for d.More() {
		t, err = d.Token()
		if err != nil {
			return p, errSchema
		}
		key, ok := t.(string)
		if !ok || keys[key] {
			return p, errSchema
		}
		keys[key] = true
		switch key {
		case "items":
			found = true
			t, err = d.Token()
			if err != nil || t != json.Delim('[') {
				return p, errSchema
			}
			for d.More() {
				if len(p.Items) >= pageSize {
					return p, errSchema
				}
				var w wireEvent
				if err = d.Decode(&w); err != nil {
					return p, errSchema
				}
				if err = validateEvent(w); err != nil {
					return p, err
				}
				p.Items = append(p.Items, w)
			}
			if _, err = d.Token(); err != nil {
				return p, errSchema
			}
		case "next_cursor":
			if err = d.Decode(&p.NextCursor); err != nil {
				return p, errSchema
			}
		default:
			var skip json.RawMessage
			if err = d.Decode(&skip); err != nil {
				return p, errSchema
			}
		}
	}
	if _, err = d.Token(); err != nil {
		return p, errSchema
	}
	if d.Decode(new(any)) != io.EOF || !found || len(p.NextCursor) > 256 || strings.ContainsAny(p.NextCursor, "\r\n\x00") {
		return p, errSchema
	}
	for i, w := range p.Items {
		if i > 0 {
			prev := p.Items[i-1]
			a, _ := time.Parse(time.RFC3339Nano, prev.Time)
			z, _ := time.Parse(time.RFC3339Nano, w.Time)
			if z.After(a) || z.Equal(a) && w.No >= prev.No {
				return p, errSchema
			}
		}
	}
	if len(p.Items) == 0 && p.NextCursor != "" {
		return p, errSchema
	}
	return p, nil
}
func validateEvent(w wireEvent) error {
	t, err := time.Parse(time.RFC3339Nano, w.Time)
	if w.No <= 0 || err != nil || t.Year() < 1970 || t.Year() > 2200 || len(w.Channels) > 16 || len(w.Source) > 256 || len(w.ZH) > 16384 || len(w.EN) > 16384 || !utf8.ValidString(w.ZH) || !utf8.ValidString(w.EN) {
		return errSchema
	}
	for _, c := range w.Channels {
		if len(c) > 64 {
			return errSchema
		}
	}
	return nil
}
func numeric(m map[string]any, keys ...string) *float64 {
	for _, key := range keys {
		v, ok := m[key]
		if !ok || v == nil {
			continue
		}
		var f float64
		switch n := v.(type) {
		case json.Number:
			var err error
			f, err = n.Float64()
			if err != nil {
				return nil
			}
		case float64:
			f = n
		default:
			return nil
		}
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Abs(f) > 1e30 {
			return nil
		}
		return &f
	}
	return nil
}
func short(m map[string]any, key string) string {
	v, _ := m[key].(string)
	if len(v) > 256 || !utf8.ValidString(v) {
		return ""
	}
	return v
}
func normalize(m map[string]any) *Data {
	if len(m) == 0 {
		return nil
	}
	d := &Data{Signal: short(m, "signal"), Symbol: short(m, "symbol"), Exchange: short(m, "exchange"), Market: short(m, "market"), Window: numeric(m, "window"), Pct: numeric(m, "pct"), Price: numeric(m, "price"), ReferencePrice: numeric(m, "base_price", "baseline_price", "ref_price"), Rule: short(m, "rule"), Session: short(m, "session"), Name: short(m, "name"), USDVolume: numeric(m, "usd_volume")}
	if d.Window != nil && (*d.Window <= 0 || *d.Window > 31536000) {
		d.Window = nil
	}
	if d.Price != nil && *d.Price <= 0 {
		d.Price = nil
	}
	if d.ReferencePrice != nil && *d.ReferencePrice <= 0 {
		d.ReferencePrice = nil
	}
	if d.USDVolume != nil && *d.USDVolume < 0 {
		d.USDVolume = nil
	}
	if *d == (Data{}) {
		return nil
	}
	return d
}
func (s *Service) fetchDetail(ctx context.Context, no int64) (result error) {
	defer func() {
		if ctx.Err() == nil {
			s.mu.Lock()
			s.detailError = ""
			if result != nil {
				s.detailError = collectionError(result)
			}
			s.mu.Unlock()
		}
	}()
	var b []byte
	var attempts int
	var state string
	if err := s.db.QueryRowContext(ctx, `SELECT item,attempts,detail_state FROM events WHERE no=?`, no).Scan(&b, &attempts, &state); err != nil {
		return err
	}
	if state != "pending" || attempts >= 3 {
		return nil
	}
	_, _, body, fetchErr := s.request(ctx, "/news/"+strconv.FormatInt(no, 10), "")
	var w wireEvent
	if fetchErr == nil {
		d := json.NewDecoder(bytes.NewReader(body))
		d.UseNumber()
		if d.Decode(&w) != nil || d.Decode(new(any)) != io.EOF || w.No != no || validateEvent(w) != nil {
			fetchErr = errSchema
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var item Item
	if err := json.Unmarshal(b, &item); err != nil {
		return err
	}
	attempts++
	if fetchErr == nil {
		item.Data = normalize(w.Data)
		item.DetailState = "ready"
	} else if attempts >= 3 {
		item.DetailState = "unavailable"
	}
	b, _ = json.Marshal(item)
	due := s.now().Add(time.Duration(attempts) * time.Minute).UnixNano()
	// The exact validated response (including unknown fields and numeric
	// spelling) is private storage, never Item/notification data. Both rows
	// commit together; FK retention bounds raw rows to the retained events.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if fetchErr == nil {
		if _, err = tx.ExecContext(ctx, `INSERT INTO raw_details(no,payload) VALUES(?,?) ON CONFLICT(no) DO UPDATE SET payload=excluded.payload`, no, body); err != nil {
			return err
		}
	}
	_, err = tx.ExecContext(ctx, `UPDATE events SET item=?,attempts=?,detail_state=?,detail_due=? WHERE no=?`, b, attempts, item.DetailState, due, no)
	if err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	return fetchErr
}
func (s *Service) fetchPage(ctx context.Context, ch string, repair bool) (result error) {
	skipped := false
	defer func() {
		if !skipped && ctx.Err() == nil {
			s.recordPage(ch, repair, result)
		}
	}()
	var cursor, etag, repairError string
	if err := s.db.QueryRowContext(ctx, `SELECT cursor,etag,(SELECT error FROM repair_state WHERE channel=key) FROM channels WHERE key=?`, ch).Scan(&cursor, &etag, &repairError); err != nil {
		return err
	}
	if repair && (cursor == "" || repairError != "") {
		skipped = true
		return nil
	}
	q := url.Values{"channel": {ch}, "limit": {strconv.Itoa(pageSize)}}
	if repair {
		q.Set("before", cursor)
		etag = ""
	}
	code, tag, b, err := s.request(ctx, "/news?"+q.Encode(), etag)
	if err == nil && code == http.StatusNotModified && repair {
		// Repair is unconditional: 304 provides no progress and must not
		// reschedule the same durable continuation forever.
		return s.pauseRepair(ctx, ch, errRepairLoop)
	}
	if err == nil && code == http.StatusNotModified {
		_, err = s.db.ExecContext(ctx, `UPDATE channels SET last_success=?,error='' WHERE key=?`, s.now().UTC().Format(time.RFC3339Nano), ch)
		return err
	}
	if err == nil {
		var p page
		p, err = decodePage(b)
		if err == nil {
			err = s.commitPage(ctx, ch, p, repair, tag, s.now())
		}
	}
	if err != nil && ctx.Err() == nil {
		message := collectionError(err)
		_, saveErr := s.db.ExecContext(ctx, `UPDATE channels SET error=? WHERE key=?`, message, ch)
		if saveErr != nil {
			return saveErr
		}
	}
	return err
}
