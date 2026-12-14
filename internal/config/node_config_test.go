package config_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

func TestConfig_NodeLocalOnly_Table(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"127.0.0.1:8080", true},
		{"127.0.0.2:1", true},
		{"[::1]:8080", true},
		{"0.0.0.0:8080", false},
		{":8080", false},
		{"[::]:8080", false},
		{"localhost:8080", false},
		{"192.168.1.5:8080", false},
		{"example.com:8080", false},
		{"not an address", false},
		{"", false},
		{"127.0.0.1", false}, // no port: unparsable
	}
	for _, c := range cases {
		if got := config.IsLocalOnlyAddr(c.addr); got != c.want {
			t.Errorf("IsLocalOnlyAddr(%q) = %v, want %v", c.addr, got, c.want)
		}
	}
}

func TestConfig_NodeLocalOnly_ComputedOnceFromHTTPAddr(t *testing.T) {
	clearEnv()
	t.Setenv("MINICLOUD_HTTP_ADDR", "127.0.0.1:8080")
	cfg, err := config.LoadCoordinatorConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.NodeLocalOnly {
		t.Error("addr 127.0.0.1:8080: NodeLocalOnly = false, want true")
	}
	// ADR-0025 OD-40 A (V3-2a, AM-10): a non-loopback address no longer starts with the node routes
	// off; it is refused at startup in every mode (TestConfig_AuthMode_Address).
	t.Setenv("MINICLOUD_HTTP_ADDR", "0.0.0.0:8080")
	if _, err := config.LoadCoordinatorConfig(); err == nil {
		t.Error("addr 0.0.0.0:8080 started; OD-40 A requires a refusal")
	}
}

func TestConfig_NodeIntervals_Validation(t *testing.T) {
	// NODE-HARDEN (OD-23): MINICLOUD_NODE_HARDWARE_MIN_INTERVAL is gone. Present with any value (empty
	// included) it is a startup error that names the two settings replacing it, never silently ignored.
	const old = "MINICLOUD_NODE_HARDWARE_MIN_INTERVAL"
	for _, v := range []string{"60s", "", "garbage"} {
		clearEnv()
		t.Setenv(old, v)
		_, err := config.LoadCoordinatorConfig()
		if err == nil || !strings.Contains(err.Error(), old) || !strings.Contains(err.Error(), "MINICLOUD_NODE_HARDWARE_MAX_CHANGES") ||
			!strings.Contains(err.Error(), "MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW") {
			t.Errorf("old key = %q: err = %v, want a startup error naming the old key and both new ones", v, err)
		}
		os.Unsetenv(old)
	}

	clearEnv()
	cfg, err := config.LoadCoordinatorConfig()
	if err != nil || cfg.NodeHardwareMaxChanges != 3 || cfg.NodeHardwareChangeWindow != time.Hour {
		t.Fatalf("defaults = %+v (err=%v), want 3 changes per 60m", cfg, err)
	}
	const (
		maxKey = "MINICLOUD_NODE_HARDWARE_MAX_CHANGES"
		winKey = "MINICLOUD_NODE_HARDWARE_CHANGE_WINDOW"
	)
	for v, want := range map[string]int{"1": 1, "3": 3, "9": 9} {
		t.Setenv(maxKey, v)
		if cfg, err := config.LoadCoordinatorConfig(); err != nil || cfg.NodeHardwareMaxChanges != want {
			t.Errorf("%s=%s: %v (err=%v)", maxKey, v, cfg, err)
		}
	}
	for _, v := range []string{"0", "10", "-1", "3.5", "x"} {
		t.Setenv(maxKey, v)
		if _, err := config.LoadCoordinatorConfig(); err == nil || !strings.Contains(err.Error(), maxKey) || !strings.Contains(err.Error(), v) {
			t.Errorf("%s=%q: err = %v, want an error naming the key and the value", maxKey, v, err)
		}
	}
	t.Setenv(maxKey, "")
	for v, want := range map[string]time.Duration{"1m": time.Minute, "60m": time.Hour, "24h": 24 * time.Hour} {
		t.Setenv(winKey, v)
		if cfg, err := config.LoadCoordinatorConfig(); err != nil || cfg.NodeHardwareChangeWindow != want {
			t.Errorf("%s=%s: %v (err=%v)", winKey, v, cfg, err)
		}
	}
	for _, v := range []string{"59s", "24h0m1s", "0s", "-1h", "60", "garbage"} {
		t.Setenv(winKey, v)
		if _, err := config.LoadCoordinatorConfig(); err == nil || !strings.Contains(err.Error(), winKey) || !strings.Contains(err.Error(), v) {
			t.Errorf("%s=%q: err = %v, want an error naming the key and the value", winKey, v, err)
		}
	}
	t.Setenv(winKey, "")

	// Worker side (NODE-HARDEN): MINICLOUD_NODE_TELEMETRY_INTERVAL is a coordinator key. The worker
	// never parses it and never fails on it, whatever the value and whether reporting is on; it only
	// records that the key is set, so it can log that it ignores it.
	const tkey = "MINICLOUD_NODE_TELEMETRY_INTERVAL"
	for _, reporting := range []string{"true", "false"} {
		for _, v := range []string{"0s", "-5s", "5", "garbage", "1ns", "45s"} {
			unsetNodeWorkerEnv(t)
			t.Setenv("MINICLOUD_NODE_REPORTING_ENABLED", reporting)
			t.Setenv(tkey, v)
			if cfg, err := config.LoadWorkerConfig(); err != nil || !cfg.NodeTelemetryIntervalSet {
				t.Errorf("reporting=%s interval %q: cfg %+v err %v, want no error and the key recorded as set", reporting, v, cfg, err)
			}
		}
		unsetNodeWorkerEnv(t)
		t.Setenv("MINICLOUD_NODE_REPORTING_ENABLED", reporting)
		if cfg, err := config.LoadWorkerConfig(); err != nil || cfg.NodeTelemetryIntervalSet {
			t.Errorf("reporting=%s, key unset: cfg %+v err %v, want not set", reporting, cfg, err)
		}
	}
}

func unsetNodeWorkerEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{"MINICLOUD_NODE_REPORTING_ENABLED", "MINICLOUD_NODE_STATE_DIR", "MINICLOUD_NODE_TELEMETRY_INTERVAL"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
}

func TestConfig_NodeReportingEnabled_StrictParse(t *testing.T) {
	const key = "MINICLOUD_NODE_REPORTING_ENABLED"
	unsetNodeWorkerEnv(t)
	if cfg, err := config.LoadWorkerConfig(); err != nil || cfg.NodeReportingEnabled {
		t.Fatalf("unset: %v, %v, want false", cfg, err)
	}
	for v, want := range map[string]bool{"": false, "true": true, "TRUE": true, "True": true, "false": false, "FALSE": false} {
		t.Setenv(key, v)
		if cfg, err := config.LoadWorkerConfig(); err != nil || cfg.NodeReportingEnabled != want {
			t.Errorf("%q: %v, %v, want %v", v, cfg, err, want)
		}
	}
	for _, v := range []string{"1", "yes", "on", " true", "ture", "true "} {
		t.Setenv(key, v)
		_, err := config.LoadWorkerConfig()
		if err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), `"`+v+`"`) {
			t.Errorf("%q: err = %v, want an error naming the key and the value", v, err)
		}
	}
}

func TestConfig_NodeStateDir_MustBeAbsolute(t *testing.T) {
	const key = "MINICLOUD_NODE_STATE_DIR"
	unsetNodeWorkerEnv(t)
	t.Setenv("MINICLOUD_NODE_REPORTING_ENABLED", "true")
	t.Setenv(key, "relative/dir")
	if _, err := config.LoadWorkerConfig(); err == nil || !strings.Contains(err.Error(), key) {
		t.Errorf("relative with reporting on: err = %v, want an error naming the key", err)
	}
	t.Setenv(key, "/abs/dir")
	if cfg, err := config.LoadWorkerConfig(); err != nil || cfg.NodeStateDir != "/abs/dir" {
		t.Errorf("absolute: %v, %v", cfg, err)
	}
	t.Setenv("MINICLOUD_NODE_REPORTING_ENABLED", "false")
	t.Setenv(key, "relative/dir")
	if cfg, err := config.LoadWorkerConfig(); err != nil || cfg.NodeStateDir != "relative/dir" {
		t.Errorf("relative with reporting off: %v, %v, want it stored unexamined", cfg, err)
	}
}

func TestConfig_NodeMaxCount_Validation(t *testing.T) {
	const key = "MINICLOUD_NODE_MAX_COUNT"
	clearEnv()
	cfg, err := config.LoadCoordinatorConfig()
	if err != nil || cfg.NodeMaxCount != 10000 {
		t.Fatalf("default = %d (err=%v), want 10000", cfg.NodeMaxCount, err)
	}
	t.Setenv(key, "25")
	if cfg, err := config.LoadCoordinatorConfig(); err != nil || cfg.NodeMaxCount != 25 {
		t.Fatalf("25 = %d (err=%v)", cfg.NodeMaxCount, err)
	}
	for _, v := range []string{"0", "-1", "1.5", "ten", "99999999999999999999"} {
		t.Setenv(key, v)
		_, err := config.LoadCoordinatorConfig()
		if err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), v) {
			t.Errorf("value %q: err = %v, want an error naming the key and the value", v, err)
		}
	}
}

// TestConfig_NodeTelemetryInterval_Coordinator (NODE-HARDEN, OD-23): the coordinator setting
// MINICLOUD_NODE_TELEMETRY_INTERVAL defaults to 10s, accepts 1s..5m inclusive, and any other value is
// a startup error naming the key and the value.
func TestConfig_NodeTelemetryInterval_Coordinator(t *testing.T) {
	const key = "MINICLOUD_NODE_TELEMETRY_INTERVAL"
	clearEnv()
	t.Setenv(key, "")
	if cfg, err := config.LoadCoordinatorConfig(); err != nil || cfg.NodeTelemetryInterval != 10*time.Second {
		t.Fatalf("default = %v (err=%v), want 10s", cfg, err)
	}
	for v, want := range map[string]time.Duration{"1s": time.Second, "2s": 2 * time.Second, "5m": 5 * time.Minute, "1000ms": time.Second} {
		t.Setenv(key, v)
		if cfg, err := config.LoadCoordinatorConfig(); err != nil || cfg.NodeTelemetryInterval != want {
			t.Errorf("%q: %v (err=%v), want %v", v, cfg, err, want)
		}
	}
	for _, v := range []string{"999ms", "0s", "-1s", "5m1s", "1h", "10", "garbage"} {
		t.Setenv(key, v)
		if _, err := config.LoadCoordinatorConfig(); err == nil || !strings.Contains(err.Error(), key) || !strings.Contains(err.Error(), v) {
			t.Errorf("value %q: err = %v, want a startup error naming the key and the value", v, err)
		}
	}
}
