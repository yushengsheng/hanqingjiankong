package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func TestRecentEventsMatchesDecodedHistory(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "history.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	since := time.Unix(10, 0)
	rows := []string{
		`{"event_id":"old","rule_id":"target"}`,
		`{"event_id":"exact","rule_id":"target","message":"first row","test":true}`,
		`{"event_id":"escaped","RULE_ID":"tar\u0067et"}`,
		`{"event_id":"duplicate","rule_id":"other","rule_id":"target"}`,
		`{"event_id":"overridden","rule_id":"target","Rule_ID":"other"}`,
		`{"event_id":"mention","message":"target","rule_id":"other"}`,
		`{"event_id":"partial","rule_id":"target-2"}`,
		`{"event_id":"ill-formed","rule_id":"target","price":"nan"}`,
		`{"event_id":"corrupt","rule_id":"target"`,
		`{"event_id":"unicode","rule_id":"测💡"}`,
		`{"event_id":"surrogate","rule_id":"测\ud83d\udca1"}`,
		`{"event_id":"invalid","rule_id":"x` + string([]byte{0xff}) + `y"}`,
		`{"event_id":"null","rule_id":null}`,
		`{"event_id":"missing"}`,
		`{"event_id":"dry","rule_id":"target"}`,
	}

	recent := []model.Event{}
	for i, payload := range rows {
		dry := i == len(rows)-1
		if _, err := s.db.Exec("INSERT INTO events(id,payload,created,dry_run) VALUES(?,?,?,?)", i, payload, since.UnixNano()+int64(i-1), dry); err != nil {
			t.Fatal(err)
		}
		var e model.Event
		if json.Unmarshal([]byte(payload), &e) != nil {
			continue
		}
		e.Test = dry || e.Test
		e.WebhookStatus = "not_queued"
		recent = append([]model.Event{e}, recent...)
	}
	if got, err := s.RecentEvents(ctx, 50); err != nil || !reflect.DeepEqual(got, recent) {
		t.Fatalf("recent history changed: %v, %d events", err, len(got))
	}
	// A scan failure on any event must still fail the lookup.
	if _, err := s.db.Exec("INSERT INTO events VALUES('bad','{}',?,'invalid')", since.UnixNano()); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecentEvents(ctx, 50); err == nil {
		t.Fatal("malformed dry_run was ignored")
	}
}

func TestStatsRetainsAllCountsAndErrors(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "stats.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ctx := context.Background()
	check := func(quotes, events, outbox int) {
		t.Helper()
		got, err := s.Stats(ctx)
		if err != nil || !reflect.DeepEqual(got, map[string]int{"quotes": quotes, "events": events, "outbox": outbox}) {
			t.Fatalf("stats = %v, %v", got, err)
		}
	}
	check(0, 0, 0)
	if _, err := s.db.Exec(`INSERT INTO quotes VALUES ('a','x','f',1,1), ('a','x','f',2,2), ('a','x','f',3,3);
        INSERT INTO events VALUES ('a','{}',1,0), ('b','{}',2,1);
        INSERT INTO outbox(id,payload,status,next_at,expires) VALUES('a','{}','accepted',0,0)`); err != nil {
		t.Fatal(err)
	}
	check(3, 2, 1)
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if got, err := s.Stats(canceled); !errors.Is(err, context.Canceled) || got != nil {
		t.Fatalf("canceled stats = %v, %v", got, err)
	}
}
