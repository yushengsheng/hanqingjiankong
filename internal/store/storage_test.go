package store

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"marketwatch/internal/model"
)

func TestDatabaseFilenameAndDryRunAreLiteral(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "prices #20%")
	path := prefix + "?test.db"
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	now := time.Now()
	q := model.Quote{Market: "binance", Symbol: "BTCUSDT", Feed: "spot", Time: now, Price: 20}
	if err := s.PutQuotes(t.Context(), []model.Quote{q}); err != nil {
		t.Fatal(err)
	}
	dry, err := Open(path + ".dry-run")
	if err != nil {
		t.Fatal(err)
	}
	defer dry.Close()
	if stats, err := dry.Stats(t.Context()); err != nil || stats["quotes"] != 0 {
		t.Fatal("dry-run read the live database", err)
	}
	if _, err := os.Stat(prefix); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("database path was truncated")
	}
}

func TestRejectAmbiguousLegacyDatabase(t *testing.T) {
	prefix := filepath.Join(t.TempDir(), "old.db")
	s, err := Open(prefix)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	path := prefix + "?note"
	if opened, err := Open(path); err == nil {
		opened.Close()
		t.Fatal("unexpected silent change of database")
	} else if !errors.Is(err, ErrAmbiguousPath) {
		t.Fatal("did not distinguish a legacy database from an I/O failure")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("ambiguous path created an empty database")
	}
}

func TestReconnectPreservesPragmasAndAtomicQuoteWrites(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "prices.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.db.SetMaxIdleConns(0) // Discard the connection with the original statements.
	s.db.SetMaxIdleConns(1)
	var wait, sync int
	if err := s.db.QueryRow("SELECT * FROM pragma_busy_timeout,pragma_synchronous").Scan(&wait, &sync); err != nil || wait != 5000 || sync != 2 {
		t.Fatalf("busy_timeout=%d, synchronous=%d, err=%v", wait, sync, err)
	}

	ctx := t.Context()
	q := model.Quote{Market: "binance", Symbol: "BTCUSDT", Feed: "spot", Time: time.Now(), Price: 20}
	if err := s.PutQuotes(ctx, []model.Quote{q, {}}); !errors.Is(err, ErrInvalidData) {
		t.Fatal("invalid batch was accepted", err)
	}
	stop, cancel := context.WithCancel(ctx)
	cancel()
	if err := s.PutQuotes(stop, []model.Quote{q}); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled write succeeded", err)
	}
	read := func() (model.Quote, error) { return s.Anchor(ctx, q.Market, q.Symbol, q.Feed, q.Time, time.Minute) }
	if _, err := read(); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("failed write was partially committed", err)
	}
	for _, price := range []float64{20, 21} {
		q.Price = price
		if err := s.WithTelegram("test").PutQuotes(ctx, []model.Quote{q}); err != nil {
			t.Fatal(err)
		}
		if got, err := read(); err != nil || got.Price != price {
			t.Fatal("upsert failed after connection replacement", err)
		}
	}
	telegramTrigger(t, s.WithTelegram("test"), "example", q.Time, time.Minute, false)
}

func TestBothDirectionsRetainIndependentQuoteProgress(t *testing.T) {
	s := openTelegramStore(t, filepath.Join(t.TempDir(), "rules.db"))
	now := time.Now()
	r, q, a := telegramQuotes("both", now)
	r.Direction = "both"
	key := ruleKey(r) + ":" + q.Feed
	future := now.Add(time.Minute).UnixNano()
	if _, err := s.db.Exec("INSERT INTO rule_state VALUES(?,'down',1,0,?)", key, future); err != nil {
		t.Fatal(err)
	}
	event, err := s.Evaluate(t.Context(), r, q, a, now, time.Hour, true)
	if err != nil || event == nil || event.Direction != "up" {
		t.Fatalf("missing up state did not initialize independently: %v, %v", event, err)
	}
	var active int
	var last int64
	if err := s.db.QueryRow("SELECT active,last_quote FROM rule_state WHERE rule_key=? AND direction='down'", key).Scan(&active, &last); err != nil || active != 1 || last != future {
		t.Fatal("down state changed on an older quote", err)
	}
}
