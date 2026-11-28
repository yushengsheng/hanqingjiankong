package diagnostics

import (
	"context"
	"database/sql"
	"encoding/json"
	_ "modernc.org/sqlite"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, statements string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "private?#.db")
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(statements); err != nil {
		t.Fatal(err)
	}
	return path
}
func sourceFixture(t *testing.T) string {
	return fixture(t, `CREATE TABLE events(id TEXT,payload TEXT); INSERT INTO events VALUES('private-id','private-message'),('other-id','secret'); CREATE TABLE outbox(status TEXT,payload TEXT); INSERT INTO outbox VALUES('accepted','secret'),('failed','secret');`)
}
func telegramFixture(t *testing.T, modern bool) string {
	column := ""
	values := ""
	if modern {
		column = ",created_at REAL NOT NULL DEFAULT 0"
		values = ",1000"
	}
	return fixture(t, `CREATE TABLE meta(key TEXT PRIMARY KEY,value TEXT NOT NULL); INSERT INTO meta VALUES('cursor','1'),('source','private-path'),('target','private-target'),('last_poll','1050'),('telegram.blocked_until','1200'),('health.archived_failed','2'); CREATE TABLE outbox(status TEXT,message TEXT`+column+`); INSERT INTO outbox VALUES('pending','private-message'`+values+`),('unknown','secret'`+values+`),('failed','secret'`+values+`);`)
}
func TestModernMetadataAndFailureSafety(t *testing.T) {
	source, telegram := sourceFixture(t), telegramFixture(t, true)
	got := collect(context.Background(), source, telegram, time.Unix(1100, 0))
	if !got.Telegram.Available || got.Telegram.OldestPendingAgeSeconds == nil || *got.Telegram.OldestPendingAgeSeconds != 100 || got.Telegram.LastPoll == nil || got.Telegram.LastPoll.Unix() != 1050 || got.Telegram.TargetPaused == nil || !*got.Telegram.TargetPaused || got.Telegram.TargetPausedUntil.Unix() != 1200 || len(got.Telegram.Counts) != 10 || len(got.Webhook.Counts) != 5 {
		t.Fatalf("modern metadata: %+v", got)
	}
	for _, tc := range []struct{ key, value string }{{"last_poll", "NaN"}, {"last_poll", "+Inf"}, {"last_poll", "-1"}, {"last_poll", "253402300800"}, {"telegram.blocked_until", "1e999"}, {"health.archived_failed", "-1"}, {"health.archived_invalid", "9007199254740992"}, {"cursor", "secret-error"}} {
		t.Run(tc.key+tc.value, func(t *testing.T) {
			path := telegramFixture(t, true)
			mutate(t, path, "INSERT OR REPLACE INTO meta VALUES(?,?)", tc.key, tc.value)
			report := collect(context.Background(), source, path, time.Unix(1100, 0))
			data, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			if report.Telegram.Available || report.Telegram.Error != "invalid_state" || report.Telegram.Counts != nil || report.Telegram.NeedsAttention != nil || strings.Contains(string(data), "secret-error") {
				t.Fatalf("invalid state looks healthy/leaks: %s", data)
			}
		})
	}
	for _, value := range []any{0} {
		path := telegramFixture(t, true)
		mutate(t, path, "UPDATE outbox SET created_at=? WHERE status='pending'", value)
		report := collect(context.Background(), source, path, time.Unix(1100, 0))
		if !report.Telegram.Available || report.Telegram.OldestPendingAgeSeconds != nil || *report.Telegram.PendingAgeUnavailableCount != 1 {
			t.Fatalf("legacy age must be unknown: %+v", report.Telegram)
		}
	}
}
func mutate(t *testing.T, path, query string, args ...any) {
	t.Helper()
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}
func TestUnavailableNeverHealthyOrCreated(t *testing.T) {
	source := sourceFixture(t)
	for _, kind := range []string{"missing", "corrupt", "unknown-schema", "unknown-status", "cancelled"} {
		t.Run(kind, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "missing.db")
			ctx := context.Background()
			switch kind {
			case "corrupt":
				if err := os.WriteFile(path, []byte("private-corrupt-database"), 0600); err != nil {
					t.Fatal(err)
				}
			case "unknown-schema":
				path = fixture(t, "CREATE TABLE arbitrary(secret TEXT)")
			case "unknown-status":
				path = telegramFixture(t, true)
				mutate(t, path, "UPDATE outbox SET status='private-state'")
			case "cancelled":
				path = telegramFixture(t, true)
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = cancelled
			}
			result := collect(ctx, source, path, time.Unix(1100, 0))
			if result.Telegram.Available || result.Telegram.Counts != nil || result.Telegram.Error == "" {
				t.Fatalf("unavailable storage looks healthy: %+v", result)
			}
			if kind == "missing" {
				if _, err := os.Stat(path); !os.IsNotExist(err) {
					t.Fatal("diagnostics created a missing DB")
				}
			}
		})
	}
	missing := filepath.Join(t.TempDir(), "missing-source.db")
	result := collect(context.Background(), missing, telegramFixture(t, true), time.Unix(1100, 0))
	if result.Webhook.Available || result.Webhook.Counts != nil || result.Telegram.SourceMaxRowID != nil || result.Telegram.UnconsumedRows != nil {
		t.Fatalf("missing source fabricated health/backlog: %+v", result)
	}
}
func TestLockedAndWALSnapshots(t *testing.T) {
	source := sourceFixture(t)
	path := telegramFixture(t, true)
	uri := url.URL{Scheme: "file", Path: path}
	db, err := sql.Open("sqlite", uri.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err = db.Exec("BEGIN EXCLUSIVE"); err != nil {
		t.Fatal(err)
	}
	result := collect(context.Background(), source, path, time.Unix(1100, 0))
	if result.Telegram.Available || result.Telegram.Counts != nil {
		t.Fatal("locked DB reported healthy")
	}
	if _, err = db.Exec("ROLLBACK; PRAGMA journal_mode=WAL; PRAGMA wal_autocheckpoint=0; INSERT INTO outbox(status,message,created_at) VALUES('sending','private-payload',1000)"); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	result = collect(context.Background(), source, path, time.Unix(1100, 0))
	if !result.Telegram.Available || result.Telegram.Counts["sending"] != 1 || !*result.Telegram.NeedsAttention || *result.Telegram.WALBytes == 0 {
		t.Fatalf("WAL data lost: %+v", result)
	}
	after, err := os.ReadFile(path + "-wal")
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("diagnostics changed WAL")
	}
	if _, err = db.Exec("UPDATE outbox SET status='accepted'; DELETE FROM meta WHERE key!='cursor'"); err != nil {
		t.Fatal(err)
	}
	result = collect(context.Background(), source, path, time.Unix(1100, 0))
	if !result.Telegram.Available || result.Telegram.LastPoll != nil || result.Telegram.TargetPausedUntil != nil || *result.Telegram.TargetPaused || *result.Telegram.NeedsAttention || result.Telegram.OldestPendingAgeSeconds != nil {
		t.Fatalf("old metadata/empty pending not supported: %+v", result.Telegram)
	}
}
func TestMissingCursorIsUnknownNotZero(t *testing.T) {
	path := telegramFixture(t, true)
	mutate(t, path, "DELETE FROM meta WHERE key='cursor'")
	result := collect(context.Background(), sourceFixture(t), path, time.Unix(1100, 0))
	if result.Telegram.Available || result.Telegram.Cursor != nil || result.Telegram.Counts != nil {
		t.Fatal("missing cursor fabricated healthy zero")
	}
}
func TestInvalidCreationTimesAndPastBackoff(t *testing.T) {
	source := sourceFixture(t)
	for _, value := range []any{"NaN", "secret", -1, 1e300} {
		path := telegramFixture(t, true)
		mutate(t, path, "UPDATE outbox SET created_at=? WHERE status='pending'", value)
		got := collect(context.Background(), source, path, time.Unix(1100, 0))
		if got.Telegram.Available || got.Telegram.Error != "invalid_state" || got.Telegram.Counts != nil {
			t.Fatalf("unsafe creation time %v accepted: %+v", value, got.Telegram)
		}
	}
	path := telegramFixture(t, true)
	mutate(t, path, "UPDATE meta SET value='1000' WHERE key='telegram.blocked_until'")
	got := collect(context.Background(), source, path, time.Unix(1100, 0))
	if got.Telegram.TargetPausedUntil == nil || got.Telegram.TargetPausedUntil.Unix() != 1000 || *got.Telegram.TargetPaused {
		t.Fatal("past backoff was erased or marked active")
	}
}
func TestReadDBEnforcesQueryOnly(t *testing.T) {
	path := telegramFixture(t, true)
	err := readDB(context.Background(), path, func(tx *sql.Tx) error {
		var enabled int
		if err := tx.QueryRow("PRAGMA query_only").Scan(&enabled); err != nil {
			return err
		}
		if enabled != 1 {
			t.Fatal("query_only not enabled")
		}
		if _, err := tx.Exec("UPDATE meta SET value='0' WHERE key='cursor'"); err == nil {
			t.Fatal("read-only connection accepted write")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
func TestLegacySchemaReadOnly(t *testing.T) {
	source, telegram := sourceFixture(t), telegramFixture(t, false)
	before, err := os.ReadFile(telegram)
	if err != nil {
		t.Fatal(err)
	}
	if err := readDB(context.Background(), telegram, func(tx *sql.Tx) error { var n int; return tx.QueryRow("SELECT COUNT(*) FROM outbox").Scan(&n) }); err != nil {
		t.Fatal(err)
	}
	got := collect(context.Background(), source, telegram, time.Unix(1100, 0))
	if !got.Telegram.Available || !got.Webhook.Available {
		t.Fatalf("valid legacy DB unavailable: %+v", got)
	}
	if got.Telegram.Counts["pending"] != 1 || got.Telegram.UnresolvedCounts["failed"] != 3 || got.Telegram.OldestPendingAgeSeconds != nil || got.Telegram.PendingAgeUnavailableCount == nil || *got.Telegram.PendingAgeUnavailableCount != 1 {
		t.Fatalf("legacy diagnostics wrong: %+v", got.Telegram)
	}
	if got.Telegram.UnconsumedRows == nil || *got.Telegram.UnconsumedRows != 1 || got.Telegram.SourceMaxRowID == nil || *got.Telegram.SourceMaxRowID != 2 {
		t.Fatalf("source backlog wrong: %+v", got.Telegram)
	}
	after, _ := os.ReadFile(telegram)
	if string(before) != string(after) {
		t.Fatal("read mutated sender DB")
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"private-id", "private-message", "private-path", "private-target", source, telegram, "payload", "source\"", "target\""} {
		if strings.Contains(string(data), secret) {
			t.Fatalf("leaked %q: %s", secret, data)
		}
	}
}
