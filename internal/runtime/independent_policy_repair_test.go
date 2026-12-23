package runtime

import (
	"context"
	"testing"
	"time"

	"marketwatch/internal/config"
)

func TestActiveEndpointHeaderChangeFencesPendingNotifications(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	cfg.Endpoints = append(cfg.Endpoints, config.Endpoint{ID: "unused", Name: "Unused", URLEnv: "UNUSED_URL", HeadersEnv: "UNUSED_HEADERS"})
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	nextSecrets := cloneValues(secrets)
	nextSecrets[cfg.Endpoints[0].HeadersEnv] = `{"X-Test":"changed"}`
	if err := c.Apply(cfg, nextSecrets, nil); err != nil {
		t.Fatal(err)
	}
	reviewRequireNoDue(t, c, now)
}

func TestUnusedEndpointChangePreservesPendingNotifications(t *testing.T) {
	c, cfg, secrets := repairLiveController(t)
	cfg.Endpoints = append(cfg.Endpoints, config.Endpoint{ID: "unused", Name: "Unused", URLEnv: "UNUSED_URL", HeadersEnv: "UNUSED_HEADERS"})
	if err := c.Apply(cfg, secrets, nil); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	e := reviewSeed(t, c.active.db, cfg.Rules[0], now, time.Hour)
	nextSecrets := cloneValues(secrets)
	nextSecrets["UNUSED_URL"] = "http://127.0.0.1:2"
	if err := c.Apply(cfg, nextSecrets, nil); err != nil {
		t.Fatal(err)
	}
	jobs, err := c.active.db.Due(context.Background(), now, 10)
	if err != nil || len(jobs) != 1 || jobs[0].Event.ID != e.ID {
		t.Fatalf("unused endpoint affected active sender: %+v %v", jobs, err)
	}
}
