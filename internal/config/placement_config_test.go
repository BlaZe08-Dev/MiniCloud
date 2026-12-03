package config_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

var placementKeys = []string{
	"MINICLOUD_RESOURCE_MEMORY_STRATEGY", "MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB", "MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT",
	"MINICLOUD_PLACEMENT_DECLINE_COOLDOWN", "MINICLOUD_PLACEMENT_MAX_DECLINES", "MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT",
	"MINICLOUD_NODE_TELEMETRY_INTERVAL",
}

// clearPlacementEnv unsets the base keys and the placement keys; t.Setenv restores them afterwards.
func clearPlacementEnv(t *testing.T) {
	t.Helper()
	clearEnv()
	for _, k := range placementKeys {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func setMem(t *testing.T, strategy, min, pct string) {
	t.Helper()
	for k, v := range map[string]string{
		"MINICLOUD_RESOURCE_MEMORY_STRATEGY":            strategy,
		"MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB": min,
		"MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT":     pct,
	} {
		if v == "-" {
			os.Unsetenv(k)
			continue
		}
		t.Setenv(k, v)
	}
}

func TestConfig_ResourceHeadroom_Validation(t *testing.T) {
	clearPlacementEnv(t)
	cfg, err := config.LoadCoordinatorConfig()
	if err != nil || cfg.ResourceMemory != (domain.MemoryHeadroom{}) {
		t.Fatalf("unset: %+v (err=%v), want not configured", cfg.ResourceMemory, err)
	}

	maxMin := "8589934591" // floor((2^53 - 1) / 2^20)
	cases := []struct {
		name, strategy, min, pct string
		want                     *domain.MemoryHeadroom // nil: startup error
		errHas                   string
	}{
		{"owner example", "dynamic", "2048", "15", &domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 2048, ReservePercent: 15}, ""},
		{"min 0 and percent 0", "dynamic", "0", "0", &domain.MemoryHeadroom{Configured: true}, ""},
		{"min -1", "dynamic", "-1", "0", nil, "MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB"},
		{"min max", "dynamic", maxMin, "0", &domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 8589934591}, ""},
		{"min max + 1", "dynamic", "8589934592", "0", nil, "MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB"},
		{"min not a number", "dynamic", "2GB", "0", nil, "MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB"},
		{"percent 99", "dynamic", "0", "99", &domain.MemoryHeadroom{Configured: true, ReservePercent: 99}, ""},
		{"percent 100", "dynamic", "0", "100", nil, "MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT"},
		{"percent -1", "dynamic", "0", "-1", nil, "MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT"},
		{"wrong strategy", "static", "0", "0", nil, "MINICLOUD_RESOURCE_MEMORY_STRATEGY"},
		{"strategy case", "Dynamic", "0", "0", nil, "MINICLOUD_RESOURCE_MEMORY_STRATEGY"},
		{"partial: strategy missing", "-", "2048", "15", nil, "MINICLOUD_RESOURCE_MEMORY_STRATEGY must be set"},
		{"partial: min missing", "dynamic", "-", "15", nil, "MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB must be set"},
		{"partial: percent missing", "dynamic", "2048", "-", nil, "MINICLOUD_RESOURCE_MEMORY_RESERVE_PERCENT must be set"},
		{"partial: two missing", "-", "-", "15", nil, "MINICLOUD_RESOURCE_MEMORY_STRATEGY, MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB"},
		{"partial: empty counts as unset", "dynamic", "", "15", nil, "MINICLOUD_RESOURCE_MEMORY_MIN_FREE_RESERVE_MB must be set"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearPlacementEnv(t)
			setMem(t, c.strategy, c.min, c.pct)
			cfg, err := config.LoadCoordinatorConfig()
			if c.want == nil {
				if err == nil || !strings.Contains(err.Error(), c.errHas) {
					t.Fatalf("err = %v, want a startup error containing %q", err, c.errHas)
				}
				return
			}
			if err != nil || cfg.ResourceMemory != *c.want {
				t.Fatalf("got %+v (err=%v), want %+v", cfg, err, *c.want)
			}
		})
	}
}

func TestConfig_PlacementSettings_Validation(t *testing.T) {
	clearPlacementEnv(t)
	cfg, err := config.LoadCoordinatorConfig()
	if err != nil || cfg.PlacementDeclineCooldown != 60*time.Second || cfg.PlacementMaxDeclines != 5 || cfg.PlacementUnplaceableTimeout != time.Hour {
		t.Fatalf("defaults: cool-down %v, cap %d, timeout %v (err=%v), want 60s, 5, 1h",
			cfg.PlacementDeclineCooldown, cfg.PlacementMaxDeclines, cfg.PlacementUnplaceableTimeout, err)
	}

	const (
		coolKey = "MINICLOUD_PLACEMENT_DECLINE_COOLDOWN"
		capKey  = "MINICLOUD_PLACEMENT_MAX_DECLINES"
		toKey   = "MINICLOUD_PLACEMENT_UNPLACEABLE_TIMEOUT"
		telKey  = "MINICLOUD_NODE_TELEMETRY_INTERVAL"
	)
	// An unset cool-down scales with the telemetry interval (owner decision 2026-12-03, V2-3a).
	for tel, want := range map[string]time.Duration{"30s": time.Minute, "31s": 62 * time.Second, "5m": 10 * time.Minute} {
		clearPlacementEnv(t)
		t.Setenv(telKey, tel)
		if cfg, err := config.LoadCoordinatorConfig(); err != nil || cfg.PlacementDeclineCooldown != want {
			t.Errorf("telemetry %s, cool-down unset: %v (err=%v), want %v", tel, cfg, err, want)
		}
	}

	cases := []struct {
		name string
		env  map[string]string
		ok   bool
		key  string // the key the error must name
	}{
		{"cool-down 10s", map[string]string{coolKey: "10s", telKey: "5s"}, true, ""},
		{"cool-down 9s", map[string]string{coolKey: "9s", telKey: "1s"}, false, coolKey},
		{"cool-down 1h", map[string]string{coolKey: "1h"}, true, ""},
		{"cool-down 1h1ns", map[string]string{coolKey: "1h0m0.000000001s"}, false, coolKey},
		{"cool-down unparsable", map[string]string{coolKey: "60"}, false, coolKey},
		{"cool-down exactly 2 x telemetry", map[string]string{coolKey: "40s", telKey: "20s"}, true, ""},
		{"cool-down below 2 x telemetry", map[string]string{coolKey: "39s", telKey: "20s"}, false, telKey},
		{"explicit 60s below 2 x telemetry", map[string]string{coolKey: "60s", telKey: "31s"}, false, telKey},
		{"cap 1", map[string]string{capKey: "1"}, true, ""},
		{"cap 0", map[string]string{capKey: "0"}, false, capKey},
		{"cap 20", map[string]string{capKey: "20"}, true, ""},
		{"cap 21", map[string]string{capKey: "21"}, false, capKey},
		{"cap unparsable", map[string]string{capKey: "five"}, false, capKey},
		{"timeout 0", map[string]string{toKey: "0"}, true, ""},
		{"timeout 0s", map[string]string{toKey: "0s"}, true, ""},
		{"timeout 59s", map[string]string{toKey: "59s"}, false, toKey},
		{"timeout 1m", map[string]string{toKey: "1m"}, true, ""},
		{"timeout 168h", map[string]string{toKey: "168h"}, true, ""},
		{"timeout 168h1s", map[string]string{toKey: "168h0m1s"}, false, toKey},
		{"timeout negative", map[string]string{toKey: "-1m"}, false, toKey},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			clearPlacementEnv(t)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			_, err := config.LoadCoordinatorConfig()
			if c.ok != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.key)) {
				t.Fatalf("err = %v, want ok=%v naming %s", err, c.ok, c.key)
			}
		})
	}
}
