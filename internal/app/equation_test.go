package app

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
)

func TestEquationCollectorCallbackUsesIndependentStoreAndDisplayOnly(t *testing.T) {
	dir := t.TempDir()
	statePath := filepath.Join(dir, "panel.json")
	original := []byte("original panel state")
	if err := os.WriteFile(statePath, original, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	callback, closeCollector := startEquationCollector(ctx, statePath, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer closeCollector()
	if callback == nil {
		t.Fatal("EquationEvents callback not connected")
	}
	got, err := callback(context.Background(), "all", "", 20)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err = json.Unmarshal(b, &body); err != nil {
		t.Fatal(err)
	}
	if body["source"] != "equationnews" || body["display_only"] != true || body["notifications_enabled"] != false {
		t.Fatalf("display-only callback contract: %s", b)
	}
	if _, err = os.Stat(statePath + ".equation.db"); err != nil {
		t.Fatalf("independent event DB missing: %v", err)
	}
	after, err := os.ReadFile(statePath)
	if err != nil || string(after) != string(original) {
		t.Fatal("collector touched panel state")
	}
}
func TestEquationCollectorStartupFailureDegradesWithoutReturningError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.json")
	if err := os.Mkdir(path+".equation.db", 0700); err != nil {
		t.Fatal(err)
	}
	callback, closeCollector := startEquationCollector(context.Background(), path, slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer closeCollector()
	if callback == nil {
		t.Fatal("fallback callback missing")
	}
	got, err := callback(context.Background(), "all", "", 20)
	if err != nil {
		t.Fatalf("optional collection must degrade, not fail panel: %v", err)
	}
	b, _ := json.Marshal(got)
	var body struct {
		Status struct {
			State string `json:"state"`
		}
	}
	_ = json.Unmarshal(b, &body)
	if body.Status.State != "unavailable" {
		t.Fatalf("startup failure not exposed safely: %s", b)
	}
}
