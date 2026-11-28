package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"marketwatch/internal/model"
	"modernc.org/sqlite"
)

type delayedCommitConnector struct {
	driver.Connector
	entered chan struct{}
	release chan struct{}
}

func (c delayedCommitConnector) Connect(ctx context.Context) (driver.Conn, error) {
	raw, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &delayedCommitConn{Conn: raw, HookRegisterer: raw.(sqlite.HookRegisterer), fixture: c}, nil
}

type delayedCommitConn struct {
	driver.Conn
	sqlite.HookRegisterer
	fixture  delayedCommitConnector
	hasGuard bool
}

func (c *delayedCommitConn) RegisterCommitHook(hook sqlite.CommitHookFn) {
	c.hasGuard = hook != nil
	if hook != nil {
		c.HookRegisterer.RegisterCommitHook(func() int32 {
			c.fixture.waitInCommit()
			return hook()
		})
	} else {
		c.HookRegisterer.RegisterCommitHook(nil)
	}
}

func (c *delayedCommitConn) BeginTx(ctx context.Context, opt driver.TxOptions) (driver.Tx, error) {
	tx, err := c.Conn.(driver.ConnBeginTx).BeginTx(ctx, opt)
	if err != nil {
		return nil, err
	}
	return delayedCommitTx{tx, c}, nil
}

type delayedCommitTx struct {
	driver.Tx
	conn *delayedCommitConn
}

func (tx delayedCommitTx) Commit() error {
	if !tx.conn.hasGuard {
		// Pause at the equivalent SQLite hook point on the old path too.
		tx.conn.HookRegisterer.RegisterCommitHook(func() int32 {
			tx.conn.fixture.waitInCommit()
			return 0
		})
		defer tx.conn.HookRegisterer.RegisterCommitHook(nil)
	}
	return tx.Tx.Commit()
}

func (c delayedCommitConnector) waitInCommit() {
	close(c.entered)
	<-c.release
}

func TestStockEventDeadlineCheckedInsideSQLiteCommit(t *testing.T) {
	for _, name := range []string{"expired", "source rejected", "fresh"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "alerts.db")
			s, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			base, err := sqlite.NewConnector(path)
			if err != nil {
				t.Fatal(err)
			}
			c := delayedCommitConnector{base, make(chan struct{}), make(chan struct{})}
			s.db = sql.OpenDB(c)
			s.db.SetMaxOpenConns(1)
			t.Cleanup(func() { _ = s.Close() })
			var release sync.Once
			unblock := func() { release.Do(func() { close(c.release) }) }
			defer unblock()
			ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
			defer cancel()
			sourceRejected := errors.New("fixture listing no longer eligible")
			result := make(chan error, 1)
			go func() {
				result <- s.RecordEventWithCommitCheck(ctx, model.Event{ID: name}, func(commit func(func(time.Time) error) error) error {
					return commit(func(time.Time) error {
						if name == "source rejected" {
							return sourceRejected
						}
						return nil
					})
				})
			}()
			select {
			case <-c.entered:
			case err := <-result:
				t.Fatalf("did not enter commit: %v", err)
			case <-time.After(2 * time.Second):
				t.Fatal("timed out before commit")
			}
			if name == "expired" {
				<-ctx.Done()
			}
			unblock()
			err = <-result
			events, readErr := s.RecentEvents(context.Background(), 10)
			if readErr != nil {
				t.Fatal(readErr)
			}
			wantErr := map[string]error{"expired": context.DeadlineExceeded, "source rejected": sourceRejected}[name]
			if wantErr != nil {
				if !errors.Is(err, wantErr) || len(events) != 0 {
					t.Fatalf("veto inside SQLite commit: err=%v, want=%v, persisted=%d", err, wantErr, len(events))
				}
			} else if err != nil || len(events) != 1 || events[0].ID != name {
				t.Fatalf("fresh commit failed: err=%v, events=%v", err, events)
			}
			if err := s.RecordEvent(context.Background(), model.Event{ID: "ordinary-after-stock"}, false); err != nil {
				t.Fatalf("commit guard leaked to ordinary event: %v", err)
			}
		})
	}
}
