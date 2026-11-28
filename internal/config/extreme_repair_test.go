package config

import (
	"math"
	"testing"
	"time"
)

func TestRepairExtremeRejectsInvalidYAMLAndMarshal(t *testing.T) {
	for _, value := range []string{".nan", ".inf", "-1", "0", "999999"} {
		t.Run(value, func(t *testing.T) {
			_, err := Parse([]byte(minimalYAML + "extreme:\n  threshold_5m: " + value + "\n"))
			if err == nil {
				t.Fatalf("invalid extreme threshold %s accepted", value)
			}
		})
	}
	for _, cd := range []string{"0s", "-1h", "1000h"} {
		t.Run(cd, func(t *testing.T) {
			_, err := Parse([]byte(minimalYAML + "extreme:\n  cooldown: " + cd + "\n"))
			if err == nil {
				t.Fatalf("invalid extreme cooldown %s accepted", cd)
			}
		})
	}
	cfg, err := Parse([]byte(minimalYAML))
	if err != nil {
		t.Fatal(err)
	}
	cfg.Extreme.Threshold5m = math.NaN()
	if _, err := Marshal(cfg); err == nil {
		t.Fatal("NaN Marshal accepted")
	}
}
func TestRepairExtremePartialDefaultsAndExplicitMute(t *testing.T) {
	cfg, err := Parse([]byte(minimalYAML + "extreme:\n  notify_wechat: false\n"))
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.Extreme.Enabled || cfg.Extreme.NotifyWechat || cfg.Extreme.Threshold24h != 50 || cfg.Extreme.Cooldown != 4*time.Hour {
		t.Fatalf("partial defaults mismatch: %+v", cfg.Extreme)
	}
	b, err := Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	again, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if *cfg.Extreme != *again.Extreme {
		t.Fatal("roundtrip changed explicit false")
	}
}
