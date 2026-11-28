package equation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestRelativeDatabasePathStaysInsideRequestedDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	s, err := New(filepath.Join("nested", "events.db"))
	if err != nil {
		t.Fatalf("relative path cannot open: %v", err)
	}
	defer s.Close()
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	if _, err = os.Stat(filepath.Join("nested", "events.db")); err != nil {
		t.Fatal(err)
	}
}

func testEvent(no int64) wireEvent {
	return wireEvent{No: no, Time: time.Unix(no, 0).UTC().Format(time.RFC3339Nano), ZH: "事件原文", Channels: []string{"pricechange"}}
}
func mustPage(t *testing.T, s *Service, p page, repair bool) {
	t.Helper()
	if err := s.commitPage(context.Background(), "pricechange", p, repair, "tag", time.Now()); err != nil {
		t.Fatal(err)
	}
}
func checkpoint(t *testing.T, s *Service) (int64, int64, string) {
	t.Helper()
	var cp, target int64
	var cursor string
	if err := s.db.QueryRow(`SELECT checkpoint_no,target_no,cursor FROM channels WHERE key='pricechange'`).Scan(&cp, &target, &cursor); err != nil {
		t.Fatal(err)
	}
	return cp, target, cursor
}
func TestRepairResumesWithoutAdvancingCheckpointOrLosingNewHead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}, NextCursor: "baseline-old"}, false)
	mustPage(t, s, page{Items: []wireEvent{testEvent(110), testEvent(109)}, NextCursor: "p2"}, false)
	cp, target, cursor := checkpoint(t, s)
	if cp != 100 || target != 110 || cursor != "p2" {
		t.Fatalf("incomplete repair advanced or lost: cp=%d target=%d cursor=%q", cp, target, cursor)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(112), testEvent(111)}, NextCursor: "new-head"}, false)
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	cp, target, cursor = checkpoint(t, s)
	if cp != 100 || target != 110 || cursor != "p2" {
		t.Fatalf("restart replaced inflight repair: %d %d %s", cp, target, cursor)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(108), testEvent(107)}, NextCursor: "p3"}, true)
	cp, _, cursor = checkpoint(t, s)
	if cp != 100 || cursor != "p3" {
		t.Fatalf("bounded repair lost continuation: %d %s", cp, cursor)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(106), testEvent(100)}, NextCursor: "older"}, true)
	cp, target, cursor = checkpoint(t, s)
	if cp != 110 || target != 0 || cursor != "" {
		t.Fatalf("completed repair wrong: %d %d %s", cp, target, cursor)
	}
	mustPage(t, s, page{Items: []wireEvent{testEvent(112), testEvent(111)}, NextCursor: "again"}, false)
	cp, target, cursor = checkpoint(t, s)
	if cp != 110 || target != 112 || cursor != "again" {
		t.Fatalf("already-seen head prematurely completed newer gap: %d %d %s", cp, target, cursor)
	}
}
func TestEventWriteAndCheckpointRollbackTogether(t *testing.T) {
	s, err := New(filepath.Join(t.TempDir(), "e.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	mustPage(t, s, page{Items: []wireEvent{testEvent(100)}}, false)
	_, err = s.db.Exec(`CREATE TRIGGER reject_checkpoint BEFORE UPDATE ON channels WHEN NEW.checkpoint_no=101 BEGIN SELECT RAISE(ABORT,'test abort'); END`)
	if err != nil {
		t.Fatal(err)
	}
	err = s.commitPage(context.Background(), "pricechange", page{Items: []wireEvent{testEvent(101), testEvent(100)}}, false, "", time.Now())
	if err == nil {
		t.Fatal("checkpoint trigger did not abort atomic event write")
	}
	got, err := s.Snapshot(context.Background(), "all", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 || got.Items[0].No != 100 {
		t.Fatalf("event leaked from failed transaction: %+v", got.Items)
	}
	cp, _, _ := checkpoint(t, s)
	if cp != 100 {
		t.Fatalf("failed commit advanced checkpoint %d", cp)
	}
}
func TestBaselineDurableRawAndNoInventedNumbers(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	event := wireEvent{No: 18064, Time: "2026-11-28T13:21:15.261Z", Channels: []string{"pricechange"}, Source: "Price Monitor", ZH: "原文合约异动"}
	if err := s.commitPage(context.Background(), "pricechange", page{Items: []wireEvent{event}}, false, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Snapshot(context.Background(), "all", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 1 {
		t.Fatalf("durable baseline missing: %+v", got)
	}
	item := got.Items[0]
	if item.No != event.No || item.Text != event.ZH || !item.Historical || item.Data != nil || item.DetailState != "pending" {
		t.Fatalf("raw baseline contract: %+v", item)
	}
	if !got.DisplayOnly || got.NotificationsEnabled {
		t.Fatalf("phase1 must be display-only: %+v", got)
	}
}
