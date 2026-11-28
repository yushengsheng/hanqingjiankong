package equation

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type Data struct {
	Signal         string   `json:"signal,omitempty"`
	Symbol         string   `json:"symbol,omitempty"`
	Exchange       string   `json:"exchange,omitempty"`
	Market         string   `json:"market,omitempty"`
	Window         *float64 `json:"window,omitempty"`
	Pct            *float64 `json:"pct,omitempty"`
	Price          *float64 `json:"price,omitempty"`
	ReferencePrice *float64 `json:"reference_price,omitempty"`
	Rule           string   `json:"rule,omitempty"`
	Session        string   `json:"session,omitempty"`
	Name           string   `json:"name,omitempty"`
	USDVolume      *float64 `json:"usd_volume,omitempty"`
}
type Item struct {
	No          int64    `json:"no"`
	Channel     string   `json:"channel"`
	Channels    []string `json:"channels"`
	PublishedAt string   `json:"published_at"`
	ReceivedAt  string   `json:"received_at"`
	Text        string   `json:"text"`
	Source      string   `json:"source"`
	URL         string   `json:"url"`
	DetailState string   `json:"detail_state"`
	Historical  bool     `json:"historical"`
	Data        *Data    `json:"data"`
}
type ChannelStatus struct {
	Key         string `json:"key"`
	Name        string `json:"name"`
	LastSuccess string `json:"last_success"`
	LastEvent   string `json:"last_event"`
	GapPending  bool   `json:"gap_pending"`
	Error       string `json:"error"`
}
type Status struct {
	State       string          `json:"state"`
	LastSuccess string          `json:"last_success"`
	RetryAt     string          `json:"retry_at"`
	Channels    []ChannelStatus `json:"channels"`
}
type Snapshot struct {
	Source               string `json:"source"`
	DisplayOnly          bool   `json:"display_only"`
	NotificationsEnabled bool   `json:"notifications_enabled"`
	Status               Status `json:"status"`
	Items                []Item `json:"items"`
	NextCursor           string `json:"next_cursor"`
	HasMore              bool   `json:"has_more"`
}
type wireEvent struct {
	No       int64          `json:"no"`
	Time     string         `json:"time"`
	Channels []string       `json:"channels"`
	Source   string         `json:"source"`
	ZH       string         `json:"zh"`
	EN       string         `json:"en"`
	URL      string         `json:"url"`
	Data     map[string]any `json:"data"`
}
type page struct {
	Items      []wireEvent `json:"items"`
	NextCursor string      `json:"next_cursor"`
}
type Service struct {
	db            *sql.DB
	client        *http.Client
	now           func() time.Time
	wait          func(context.Context, time.Duration) error
	nextRequest   time.Time
	failures      int
	mu            sync.Mutex
	cancel        context.CancelFunc
	done          chan struct{}
	closed        bool
	closeOnce     sync.Once
	closeErr      error
	health        map[string]channelHealth
	workerStopped bool
	detailError   string
}

var channels = []struct{ key, name string }{{"pricechange", "短时价格异动"}, {"major", "巨幅异动"}, {"tfmoves", "美股异动"}}

func Unavailable() Snapshot {
	out := Snapshot{Source: "equationnews", DisplayOnly: true, Items: []Item{}, Status: Status{State: "unavailable", Channels: []ChannelStatus{}}}
	for _, c := range channels {
		out.Status.Channels = append(out.Status.Channels, ChannelStatus{Key: c.key, Name: c.name, Error: "采集暂不可用，原监控不受影响"})
	}
	return out
}

func validChannel(ch string) bool {
	for _, c := range channels {
		if c.key == ch {
			return true
		}
	}
	return false
}
func New(path string) (*Service, error) {
	if path == "" {
		return nil, errors.New("事件数据库路径为空")
	}
	var err error
	path, err = filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	_ = f.Close()
	if err := os.Chmod(path, 0600); err != nil {
		return nil, err
	}
	u := url.URL{Scheme: "file", Path: path}
	q := url.Values{"_pragma": {"busy_timeout(2000)", "foreign_keys(1)"}}
	u.RawQuery = q.Encode()
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`PRAGMA journal_mode=WAL; PRAGMA synchronous=FULL;
 CREATE TABLE IF NOT EXISTS events(no INTEGER PRIMARY KEY,published INTEGER NOT NULL,received INTEGER NOT NULL,item BLOB NOT NULL,detail_state TEXT NOT NULL DEFAULT 'pending',attempts INTEGER NOT NULL DEFAULT 0,detail_due INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE IF NOT EXISTS event_channels(no INTEGER NOT NULL REFERENCES events(no) ON DELETE CASCADE,channel TEXT NOT NULL,PRIMARY KEY(no,channel));
 CREATE TABLE IF NOT EXISTS raw_details(no INTEGER PRIMARY KEY REFERENCES events(no) ON DELETE CASCADE,payload BLOB NOT NULL CHECK(length(payload)>0 AND length(payload)<=1048576));
 CREATE TABLE IF NOT EXISTS seen(no INTEGER PRIMARY KEY);
 CREATE TABLE IF NOT EXISTS channels(key TEXT PRIMARY KEY, initialized INTEGER NOT NULL DEFAULT 0,checkpoint_time INTEGER NOT NULL DEFAULT 0,checkpoint_no INTEGER NOT NULL DEFAULT 0,target_time INTEGER NOT NULL DEFAULT 0,target_no INTEGER NOT NULL DEFAULT 0,cursor TEXT NOT NULL DEFAULT '',gap_lost INTEGER NOT NULL DEFAULT 0,etag TEXT NOT NULL DEFAULT '',last_success TEXT NOT NULL DEFAULT '',last_event TEXT NOT NULL DEFAULT '',error TEXT NOT NULL DEFAULT '');
 CREATE TABLE IF NOT EXISTS meta(key TEXT PRIMARY KEY,value TEXT NOT NULL);
 CREATE TABLE IF NOT EXISTS repair_state(channel TEXT PRIMARY KEY REFERENCES channels(key),floor_time INTEGER NOT NULL DEFAULT 0,floor_no INTEGER NOT NULL DEFAULT 0,tail_time INTEGER NOT NULL DEFAULT 0,tail_no INTEGER NOT NULL DEFAULT 0,visited BLOB NOT NULL DEFAULT '[]',steps INTEGER NOT NULL DEFAULT 0,error TEXT NOT NULL DEFAULT '');
 CREATE INDEX IF NOT EXISTS event_order ON events(published DESC,no DESC);
 CREATE INDEX IF NOT EXISTS detail_pending ON events(detail_state,detail_due);`)
	if err == nil {
		for _, c := range channels {
			_, err = db.Exec(`INSERT OR IGNORE INTO channels(key) VALUES(?)`, c.key)
			if err != nil {
				break
			}
		}
		if err == nil {
			// Legacy lost gaps retain the last captured target as the floor of
			// future intervals, without rewriting an unproved checkpoint.
			_, err = db.Exec(`INSERT OR IGNORE INTO repair_state(channel,floor_time,floor_no,tail_time,tail_no,visited) SELECT key,CASE WHEN gap_lost!=0 AND cursor='' THEN target_time ELSE checkpoint_time END,CASE WHEN gap_lost!=0 AND cursor='' THEN target_no ELSE checkpoint_no END,CASE WHEN cursor!='' THEN target_time ELSE 0 END,CASE WHEN cursor!='' THEN target_no ELSE 0 END,CASE WHEN cursor='' THEN '[]' ELSE json_array(cursor) END FROM channels`)
		}
	}
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	return &Service{db: db, client: newClient(), now: time.Now, wait: sleepContext}, nil
}
func (s *Service) Close() error {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.closed = true
		cancel, done := s.cancel, s.done
		s.mu.Unlock()
		if cancel != nil {
			cancel()
		}
		if done != nil {
			<-done
		}
		s.client.CloseIdleConnections()
		s.closeErr = s.db.Close()
	})
	return s.closeErr
}
func (s *Service) Snapshot(ctx context.Context, channel, before string, limit int) (Snapshot, error) {
	out := Snapshot{Source: "equationnews", DisplayOnly: true, Items: []Item{}, Status: Status{State: "starting", Channels: []ChannelStatus{}}}
	if channel != "all" && !validChannel(channel) || limit < 1 || limit > 50 {
		return out, errors.New("无效的事件查询")
	}
	var beforeTime, beforeNo int64
	if before != "" {
		b, err := base64.RawURLEncoding.DecodeString(before)
		if err != nil || len(before) > 128 {
			return out, errors.New("无效的分页游标")
		}
		if _, err = fmt.Sscanf(string(b), "%d:%d", &beforeTime, &beforeNo); err != nil || beforeTime <= 0 || beforeNo <= 0 || string(b) != fmt.Sprintf("%d:%d", beforeTime, beforeNo) {
			return out, errors.New("无效的分页游标")
		}
	}
	health, runtimeError := s.healthSnapshot()
	allFresh := true
	for _, c := range channels {
		cs := ChannelStatus{Key: c.key, Name: c.name}
		var cursor, repairError string
		var lost int
		if err := s.db.QueryRowContext(ctx, `SELECT last_success,last_event,cursor,error,gap_lost,(SELECT error FROM repair_state WHERE channel=key) FROM channels WHERE key=?`, c.key).Scan(&cs.LastSuccess, &cs.LastEvent, &cursor, &cs.Error, &lost, &repairError); err != nil {
			return out, err
		}
		cs.GapPending = cursor != "" || lost != 0
		cs.Error = appendStatusError(cs.Error, repairError)
		if lost != 0 {
			cs.Error = appendStatusError(cs.Error, "存在历史未补齐缺口")
		}
		h := health[c.key]
		cs.Error = appendStatusError(cs.Error, h.latestError)
		cs.Error = appendStatusError(cs.Error, h.repairError)
		cs.Error = appendStatusError(cs.Error, runtimeError)
		if h.latestSuccess.IsZero() {
			allFresh = false
		} else if age := s.now().Sub(h.latestSuccess); age < 0 || age >= healthMaxAge {
			allFresh = false
			cs.Error = appendStatusError(cs.Error, "最近采集成功已过期，等待恢复")
		}
		out.Status.Channels = append(out.Status.Channels, cs)
		if newerTimestamp(cs.LastSuccess, out.Status.LastSuccess) {
			out.Status.LastSuccess = cs.LastSuccess
		}
		if cs.Error != "" || cs.GapPending {
			out.Status.State = "degraded"
		}
	}
	if out.Status.State == "starting" && allFresh {
		out.Status.State = "ok"
	}
	_ = s.db.QueryRowContext(ctx, `SELECT value FROM meta WHERE key='retry_at'`).Scan(&out.Status.RetryAt)
	if t, err := time.Parse(time.RFC3339Nano, out.Status.RetryAt); err == nil && t.After(s.now()) {
		out.Status.State = "degraded"
	}
	query := `SELECT e.no,e.published,e.item FROM events e WHERE 1=1`
	args := []any{}
	if channel != "all" {
		query += ` AND EXISTS(SELECT 1 FROM event_channels c WHERE c.no=e.no AND c.channel=?)`
		args = append(args, channel)
	}
	if before != "" {
		query += ` AND (published<? OR (published=? AND e.no<?))`
		args = append(args, beforeTime, beforeTime, beforeNo)
	}
	query += ` ORDER BY published DESC,e.no DESC LIMIT ?`
	args = append(args, limit+1)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return out, err
	}
	type stored struct {
		no, ts int64
		item   Item
	}
	records := []stored{}
	for rows.Next() {
		var r stored
		var b []byte
		if err = rows.Scan(&r.no, &r.ts, &b); err != nil {
			break
		}
		if err = json.Unmarshal(b, &r.item); err != nil {
			break
		}
		records = append(records, r)
	}
	if err == nil {
		err = rows.Err()
	}
	_ = rows.Close()
	if err != nil {
		return out, err
	}
	out.HasMore = len(records) > limit
	if out.HasMore {
		records = records[:limit]
	}
	for _, r := range records {
		item := r.item
		item.Channels = []string{}
		for _, c := range channels {
			var found int
			if err = s.db.QueryRowContext(ctx, `SELECT count(*) FROM event_channels WHERE no=? AND channel=?`, r.no, c.key).Scan(&found); err != nil {
				return out, err
			}
			if found > 0 && (channel == "all" || c.key == channel) {
				item.Channels = append(item.Channels, c.key)
			}
		}
		if len(item.Channels) > 0 {
			item.Channel = item.Channels[0]
		}
		out.Items = append(out.Items, item)
	}
	if out.HasMore && len(records) > 0 {
		last := records[len(records)-1]
		out.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%d:%d", last.ts, last.no)))
	}
	return out, nil
}
func (s *Service) commitPage(ctx context.Context, channel string, p page, repair bool, etag string, now time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var initialized int
	var cpTime, cpNo, targetTime, targetNo int64
	var cursor string
	var lost int
	if err = tx.QueryRowContext(ctx, `SELECT initialized,checkpoint_time,checkpoint_no,target_time,target_no,cursor,gap_lost FROM channels WHERE key=?`, channel).Scan(&initialized, &cpTime, &cpNo, &targetTime, &targetNo, &cursor, &lost); err != nil {
		return err
	}
	r, err := readRepair(ctx, tx, channel)
	if err != nil {
		return err
	}
	if repair {
		guardErr := r.guard(p)
		if guardErr == nil && p.NextCursor != "" && len(r.visited) >= maxRepairPages {
			guardErr = errRepairBudget
		}
		if guardErr != nil {
			r.blocked = collectionError(guardErr)
			if err = r.save(ctx, tx, channel); err != nil {
				return err
			}
			if err = tx.Commit(); err != nil {
				return err
			}
			return guardErr
		}
	}
	floorTime, floorNo := cpTime, cpNo
	if newerPair(r.floorTime, r.floorNo, floorTime, floorNo) {
		floorTime, floorNo = r.floorTime, r.floorNo
	}
	headTime, headNo := int64(0), int64(0)
	reached := false
	if len(p.Items) > 0 {
		t, _ := time.Parse(time.RFC3339Nano, p.Items[0].Time)
		headTime, headNo = t.UnixNano(), p.Items[0].No
	}
	for _, w := range p.Items {
		t, _ := time.Parse(time.RFC3339Nano, w.Time)
		if !newerPair(t.UnixNano(), w.No, floorTime, floorNo) {
			reached = true
		}
	}
	if initialized == 0 {
		cpTime, cpNo = headTime, headNo
		r.floorTime, r.floorNo = cpTime, cpNo
	} else if repair || cursor == "" {
		if !repair {
			targetTime, targetNo = headTime, headNo
		}
		if !newerPair(targetTime, targetNo, floorTime, floorNo) {
			targetTime, targetNo = floorTime, floorNo
			reached = true
		}
		if reached || cpNo == 0 && p.NextCursor == "" {
			cpTime, cpNo = targetTime, targetNo
			targetTime, targetNo = 0, 0
			cursor = ""
			r = repairState{floorTime: cpTime, floorNo: cpNo, visited: []string{}}
		} else if p.NextCursor == "" {
			cursor = ""
			lost = 1
			// Seal only this unavailable interval; later gaps may bridge to its
			// captured target. The historical lost warning remains sticky.
			r = repairState{floorTime: targetTime, floorNo: targetNo, visited: []string{}}
		} else {
			cursor = p.NextCursor
			if !repair {
				r.start(p)
			} else {
				r.tailTime, r.tailNo = pageTail(p)
				r.visited = append(r.visited, p.NextCursor)
				r.steps++
			}
		}
	}
	if err = r.save(ctx, tx, channel); err != nil {
		return err
	}
	for _, w := range p.Items {
		t, err := time.Parse(time.RFC3339Nano, w.Time)
		if err != nil {
			return err
		}
		var seen int
		if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM seen WHERE no=?`, w.No).Scan(&seen); err != nil {
			return err
		}
		if seen == 0 {
			text := w.ZH
			if text == "" {
				text = w.EN
			}
			item := Item{No: w.No, Channel: channel, Channels: []string{channel}, PublishedAt: t.UTC().Format(time.RFC3339Nano), ReceivedAt: now.UTC().Format(time.RFC3339Nano), Text: text, Source: w.Source, URL: fmt.Sprintf("https://eqn.news/monitor/%d", w.No), DetailState: "pending", Historical: initialized == 0}
			b, _ := json.Marshal(item)
			if _, err = tx.ExecContext(ctx, `INSERT INTO events(no,published,received,item) VALUES(?,?,?,?)`, w.No, t.UnixNano(), now.UnixNano(), b); err != nil {
				return err
			}
			if _, err = tx.ExecContext(ctx, `INSERT INTO seen(no) VALUES(?)`, w.No); err != nil {
				return err
			}
		}
		for _, c := range append(w.Channels, channel) {
			if validChannel(c) {
				if _, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO event_channels(no,channel) SELECT no,? FROM events WHERE no=?`, c, w.No); err != nil {
					return err
				}
			}
		}
	}
	lastEvent := ""
	if len(p.Items) > 0 {
		lastEvent = p.Items[0].Time
	}
	_, err = tx.ExecContext(ctx, `UPDATE channels SET initialized=1,checkpoint_time=?,checkpoint_no=?,target_time=?,target_no=?,cursor=?,last_success=?,last_event=CASE WHEN ?='' OR last_event>? THEN last_event ELSE ? END,error='',etag=CASE WHEN ? THEN etag ELSE ? END WHERE key=?`, cpTime, cpNo, targetTime, targetNo, cursor, now.UTC().Format(time.RFC3339Nano), lastEvent, lastEvent, lastEvent, repair, etag, channel)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE channels SET gap_lost=? WHERE key=?`, lost, channel); err != nil {
		return err
	}
	// Completing an older repair invalidates the latest ETag: a newer head may
	// already be stored, but its bridge to this checkpoint has not been proved.
	if repair && cursor == "" {
		if _, err = tx.ExecContext(ctx, `UPDATE channels SET etag='' WHERE key=?`, channel); err != nil {
			return err
		}
	}
	// Retention is independent of seen/checkpoints; old bodies never rewind them.
	// Keep seen tombstones for now: age/row-cap pruning would resurrect old IDs
	// returned by a later page or another channel. Safe compaction needs a durable
	// cross-channel historical admission floor (including unfinished/lost gaps),
	// not just the body TTL or one channel's checkpoint. This table is NOT yet
	// hard-bounded; retain correctness until that separate policy is specified.
	if _, err = tx.ExecContext(ctx, `DELETE FROM events WHERE received<? OR no IN (SELECT no FROM events ORDER BY published DESC,no DESC LIMIT -1 OFFSET 10000)`, now.Add(-30*24*time.Hour).UnixNano()); err != nil {
		return err
	}
	return tx.Commit()
}
