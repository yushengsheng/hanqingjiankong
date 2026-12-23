package diagnostics

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T) (string, *sql.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private?#.db")
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	_, err = db.Exec(`
		CREATE TABLE outbox(status TEXT,payload TEXT);
		INSERT INTO outbox VALUES('accepted','private-message'),('failed','private-message');
		CREATE TABLE telegram_outbox(status TEXT,route TEXT);
		INSERT INTO telegram_outbox VALUES('accepted','private-target'),('accepted','private-target'),('retryable','private-target');
	`)
	if err != nil {
		t.Fatal(err)
	}
	return path, db
}

func TestSharedDatabaseOnlyReportsQueueAggregates(t *testing.T) {
	path, _ := fixture(t)
	got := collect(context.Background(), path, time.Unix(1100, 0))
	webhook, telegram := got.Webhook, got.Telegram
	if !webhook.Available || len(webhook.Counts) != 5 || webhook.Counts["accepted"] != 1 || webhook.NeedsAttention == nil || !*webhook.NeedsAttention {
		t.Fatalf("wrong webhook diagnostics: %+v", webhook)
	}
	if !telegram.Available || len(telegram.Counts) != 8 || telegram.Counts["accepted"] != 2 || telegram.Counts["retryable"] != 1 || telegram.NeedsAttention == nil || *telegram.NeedsAttention {
		t.Fatalf("wrong telegram diagnostics: %+v", telegram)
	}
	if webhook.DatabaseBytes == nil || *webhook.DatabaseBytes == 0 || webhook.WALBytes == nil || telegram.DatabaseBytes != nil || telegram.WALBytes != nil {
		t.Fatal("expected one set of database sizes under webhook")
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "private") || strings.Contains(string(data), path) {
		t.Fatal("diagnostics disclosed message, target or path")
	}
}

func TestInvalidQueueDoesNotHideOtherQueue(t *testing.T) {
	for _, query := range []string{
		"UPDATE telegram_outbox SET status='private-state'",
		"DROP TABLE telegram_outbox",
	} {
		path, db := fixture(t)
		if _, err := db.Exec(query); err != nil {
			t.Fatal(err)
		}
		got := collect(context.Background(), path, time.Unix(1100, 0))
		want := "invalid_state"
		if strings.HasPrefix(query, "DROP") {
			want = "unavailable"
		}
		if !got.Webhook.Available || got.Telegram.Available || got.Telegram.Error != want || got.Telegram.Counts != nil || got.Telegram.NeedsAttention != nil {
			t.Fatal("invalid queue reported healthy, disclosed status or masked webhook health")
		}
	}
}

func TestUnavailableNeverHealthyOrCreated(t *testing.T) {
	for _, kind := range []string{"missing", "corrupt", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "missing.db")
			ctx := context.Background()
			switch kind {
			case "corrupt":
				if err := os.WriteFile(path, []byte("private-corrupt-database"), 0600); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				path, _ = fixture(t)
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			}
			result := collect(ctx, path, time.Unix(1100, 0))
			for _, q := range []Storage{result.Webhook, result.Telegram} {
				if q.Available || q.Counts != nil || q.Error == "" || q.NeedsAttention != nil {
					t.Fatal("unavailable storage looks healthy")
				}
			}
			if kind == "missing" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("diagnostics created a missing DB")
				}
			}
		})
	}
}

func TestLockedAndWALSnapshots(t *testing.T) {
	path, db := fixture(t)
	if _, err := db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	result := collect(context.Background(), path, time.Unix(1100, 0))
	if result.Telegram.Available || result.Webhook.Available {
		t.Fatal("locked DB reported healthy")
	}
	if _, err := db.Exec("ROLLBACK; PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; INSERT INTO telegram_outbox VALUES('unknown','private-target')"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	result = collect(context.Background(), path, time.Unix(1100, 0))
	if !result.Telegram.Available || result.Telegram.Counts["unknown"] != 1 || !*result.Telegram.NeedsAttention || result.Webhook.WALBytes == nil || *result.Webhook.WALBytes == 0 {
		t.Fatalf("WAL data lost: %+v", result)
	}
	after, err := os.ReadFile(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("diagnostics changed WAL")
	}
}

func TestReadDBEnforcesQueryOnly(t *testing.T) {
	path, _ := fixture(t)
	err := readDB(context.Background(), path, func(tx *sql.Tx) error {
		var enabled int
		if err := tx.QueryRow("PRAGMA query_only").Scan(&enabled); err != nil {
			return err
		}
		if enabled != 1 {
			t.Fatal("query_only not enabled")
		}
		if _, err := tx.Exec("UPDATE telegram_outbox SET status='accepted'"); err == nil {
			t.Fatal("read-only connection accepted write")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
