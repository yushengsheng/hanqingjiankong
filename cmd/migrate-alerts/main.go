// migrate-alerts performs an explicit, offline schema migration after backup.
// It never contacts providers or notification services and never prints secrets.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"marketwatch/internal/config"
	"marketwatch/internal/webpanel"
)

func main() {
	basePath := flag.String("config", "", "base YAML path")
	statePath := flag.String("state", "", "managed JSON path")
	equitySource := flag.String("equity-source", "", "source-only change; requires modern alerts and preserves rules")
	outputPath := flag.String("output", "", "new managed JSON destination; must not already exist")
	flag.Parse()
	if *basePath == "" || *statePath == "" || *outputPath == "" {
		fail("config/state/output are required")
	}
	base, err := config.Load(*basePath)
	if err != nil {
		fail("base configuration unavailable")
	}
	old, secrets, err := webpanel.LoadManaged(*statePath, base)
	if err != nil {
		fail("managed state unavailable")
	}
	next := old
	if *equitySource != "" {
		if old.Alerts == nil || (*equitySource != "binance_futures" && *equitySource != "alpaca" && *equitySource != "binance_stocks") {
			fail("source-only change requires a modern configuration and valid source")
		}
		next.EquitySource = *equitySource
	} else {
		next, err = config.UpgradeToSymbolAlerts(old)
		if err != nil {
			fail("configuration cannot be migrated")
		}
	}
	if old.DryRun != next.DryRun {
		fail("migration must preserve notification mode")
	}
	if old.Markets != nil && (!reflect.DeepEqual(old.Markets.Binance.Symbols, next.Markets.Binance.Symbols) || !reflect.DeepEqual(old.Markets.Alpaca.Symbols, next.Markets.Alpaca.Symbols)) {
		fail("migration must preserve watched symbols")
	}
	canonical, err := config.Marshal(next)
	if err != nil {
		fail("migrated configuration failed validation")
	}
	payload, err := json.MarshalIndent(struct {
		Version int               `json:"version"`
		Config  string            `json:"config"`
		Secrets map[string]string `json:"secrets"`
	}{1, string(canonical), secrets}, "", "  ")
	if err != nil {
		fail("migrated state encoding failed")
	}
	f, err := os.OpenFile(*outputPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		fail("output must be a new private path")
	}
	cleanup := true
	defer func() {
		f.Close()
		if cleanup {
			os.Remove(*outputPath)
		}
	}()
	if _, err = f.Write(payload); err != nil {
		fail("output write failed")
	}
	if err = f.Sync(); err != nil {
		fail("output sync failed")
	}
	if err = f.Close(); err != nil {
		fail("output close failed")
	}
	restored, restoredSecrets, err := webpanel.LoadManaged(*outputPath, base)
	if err != nil || restored.Alerts == nil || !reflect.DeepEqual(secrets, restoredSecrets) || restored.DryRun != old.DryRun {
		fail("migration readback failed")
	}
	if dir, err := os.Open(filepath.Dir(*outputPath)); err == nil {
		_ = dir.Sync()
		_ = dir.Close()
	}
	if *equitySource != "" && (!reflect.DeepEqual(restored.Alerts, old.Alerts) || !reflect.DeepEqual(restored.Endpoints, old.Endpoints) || !reflect.DeepEqual(restored.Markets, old.Markets)) {
		fail("source-only migration changed unrelated policies")
	}
	cleanup = false
	removed := len(old.Rules) - len(restored.Rules)
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"migration": "validated", "legacy_alert_rules_removed": removed, "active_rules": len(restored.Rules), "dry_run": restored.DryRun, "endpoint_count": len(restored.Endpoints), "credentials_preserved": true, "equity_source": restored.EquitySource})
}
func fail(message string) { fmt.Fprintln(os.Stderr, message); os.Exit(1) }
