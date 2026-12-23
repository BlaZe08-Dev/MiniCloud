package config_test

import (
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

func TestAudit_V35k_Config_EveryInvalidSettingNamesIt(t *testing.T) {
	cases := []struct {
		key, val string
	}{
		{"MINICLOUD_MAX_CONNS_PER_ADDRESS", "-1"},
		{"MINICLOUD_MAX_CONNS_PER_ADDRESS", "abc"},
		{"MINICLOUD_AUTH_FAILURES_BEFORE_BAN", "-1"},
		{"MINICLOUD_AUTH_FAILURES_BEFORE_BAN", "abc"},
		{"MINICLOUD_AUTH_FAILURE_WINDOW", "500ms"},
		{"MINICLOUD_AUTH_FAILURE_WINDOW", "bad"},
		{"MINICLOUD_AUTH_BAN_DURATION", "0s"},
		{"MINICLOUD_AUTH_BAN_DURATION", "bad"},
		{"MINICLOUD_LIMIT_EXEMPT_ADDRESSES", "not-an-ip"},
		{"MINICLOUD_LIMIT_EXEMPT_ADDRESSES", "10.0.0.5/24"},
		{"MINICLOUD_LIMIT_EXEMPT_ADDRESSES", "fe80::1%eth0"},
		{"MINICLOUD_LIMIT_EXEMPT_ADDRESSES", "10.0.0.1,,10.0.0.2"},
		{"MINICLOUD_LIMIT_EXEMPT_ADDRESSES", "   "},
		{"MINICLOUD_LIMIT_IPV6_PREFIX", "31"},
		{"MINICLOUD_LIMIT_IPV6_PREFIX", "129"},
		{"MINICLOUD_LIMIT_TABLE_MAX", "256"}, // equal to DefaultMaxConns
	}
	for _, tc := range cases {
		t.Run(tc.key+"="+tc.val, func(t *testing.T) {
			t.Setenv(tc.key, tc.val)
			_, err := config.LoadCoordinatorConfig()
			if err == nil {
				t.Fatalf("expected error for %s=%q, got nil", tc.key, tc.val)
			}
			if !strings.Contains(err.Error(), tc.key) {
				t.Fatalf("error %q does not name setting %s", err.Error(), tc.key)
			}
		})
	}
}

func TestAudit_V35k_Config_OldEnvStartsAndHighMaxConnsRefuses(t *testing.T) {
	// Upgrade with old settings (none of the 7 new names set) starts with defaults.
	t.Setenv("MINICLOUD_HTTP_ADDR", "127.0.0.1:8080")
	t.Setenv("MINICLOUD_MAX_CONNS", "256")
	cfg, err := config.LoadCoordinatorConfig()
	if err != nil {
		t.Fatalf("old env failed: %v", err)
	}
	if cfg.MaxConnsPerAddress != config.DefaultMaxConnsPerAddress || cfg.LimitTableMax != config.DefaultLimitTableMax {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}

	// Existing MINICLOUD_MAX_CONNS >= 100000 without larger MINICLOUD_LIMIT_TABLE_MAX refuses startup.
	t.Setenv("MINICLOUD_MAX_CONNS", "100000")
	if _, err := config.LoadCoordinatorConfig(); err == nil || !strings.Contains(err.Error(), "MINICLOUD_LIMIT_TABLE_MAX") {
		t.Fatalf("expected MINICLOUD_LIMIT_TABLE_MAX error for MAX_CONNS=100000, got %v", err)
	}

	t.Setenv("MINICLOUD_LIMIT_TABLE_MAX", "100001")
	if _, err := config.LoadCoordinatorConfig(); err != nil {
		t.Fatalf("expected MAX_CONNS=100000 with TABLE_MAX=100001 to succeed, got %v", err)
	}
}
