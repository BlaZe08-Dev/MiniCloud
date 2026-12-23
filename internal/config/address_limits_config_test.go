package config

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestConfig_AddressLimits_DefaultsAndOverrides(t *testing.T) {
	assignmentEnv(t, nil)
	cfg, err := LoadCoordinatorConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.MaxConnsPerAddress != 64 || cfg.AuthFailuresBeforeBan != 20 || cfg.AuthFailureWindow != time.Minute ||
		cfg.AuthBanDuration != 5*time.Minute || len(cfg.LimitExemptAddresses) != 0 || cfg.LimitIPv6Prefix != 64 || cfg.LimitTableMax != 100000 {
		t.Errorf("defaults differ from ADR-0028 Section 18.4: %+v", cfg)
	}

	assignmentEnv(t, map[string]string{
		"MINICLOUD_MAX_CONNS_PER_ADDRESS": "0", "MINICLOUD_AUTH_FAILURES_BEFORE_BAN": "0",
		"MINICLOUD_AUTH_FAILURE_WINDOW": "1s", "MINICLOUD_AUTH_BAN_DURATION": "1h",
		"MINICLOUD_LIMIT_EXEMPT_ADDRESSES": "192.168.1.14, 10.8.0.0/24,fd00::/32,::ffff:100.86.149.114",
		"MINICLOUD_LIMIT_IPV6_PREFIX":      "128", "MINICLOUD_MAX_CONNS": "10", "MINICLOUD_LIMIT_TABLE_MAX": "11",
	})
	if cfg, err = LoadCoordinatorConfig(); err != nil {
		t.Fatal(err)
	}
	want := []netip.Prefix{netip.MustParsePrefix("192.168.1.14/32"), netip.MustParsePrefix("10.8.0.0/24"),
		netip.MustParsePrefix("fd00::/32"), netip.MustParsePrefix("100.86.149.114/32")}
	if cfg.MaxConnsPerAddress != 0 || cfg.AuthFailuresBeforeBan != 0 || cfg.AuthFailureWindow != time.Second ||
		cfg.AuthBanDuration != time.Hour || !slices.Equal(cfg.LimitExemptAddresses, want) || cfg.LimitIPv6Prefix != 128 || cfg.LimitTableMax != 11 {
		t.Errorf("overrides not applied: %+v", cfg)
	}
}

func TestConfig_AddressLimits_InvalidRefusesStartup(t *testing.T) {
	for _, tc := range []struct {
		key  string
		bads []string
	}{
		{"MINICLOUD_MAX_CONNS_PER_ADDRESS", []string{"-1", "abc", "1.5"}},
		{"MINICLOUD_AUTH_FAILURES_BEFORE_BAN", []string{"-1", "abc"}},
		{"MINICLOUD_AUTH_FAILURE_WINDOW", []string{"0", "999ms", "-1m", "60", "abc"}},
		{"MINICLOUD_AUTH_BAN_DURATION", []string{"0", "999ms", "-1m", "300", "abc"}},
		{"MINICLOUD_LIMIT_IPV6_PREFIX", []string{"0", "31", "129", "-64", "abc"}},
		{"MINICLOUD_LIMIT_TABLE_MAX", []string{"0", "-1", "255", "256", "abc"}}, // MINICLOUD_MAX_CONNS is 256
		{"MINICLOUD_LIMIT_EXEMPT_ADDRESSES", []string{"office", "10.0.0.0/33", "10.0.0.5/24", "10.0.0.1,", ",10.0.0.1", " ",
			"10.0.0.1:8443", "fe80::1%eth0", "::ffff:10.0.0.0/104", "10.0.0.1;10.0.0.2"}},
	} {
		for _, bad := range tc.bads {
			t.Run(tc.key+"="+bad, func(t *testing.T) {
				assignmentEnv(t, map[string]string{tc.key: bad})
				if _, err := LoadCoordinatorConfig(); err == nil || !strings.Contains(err.Error(), tc.key) {
					t.Fatalf("err = %v, want a refusal naming %s", err, tc.key)
				}
			})
		}
	}
}

// TestConfig_HTTPAddr_FixedPorts (V3-5h1-audit F6): an empty port is refused, and so is port 0 in a
// list; port 0 alone stays valid for tests.
func TestConfig_HTTPAddr_FixedPorts(t *testing.T) {
	for _, bad := range []string{"127.0.0.1:", ":", "127.0.0.1:0,127.0.0.2:8080", "127.0.0.1:8080,127.0.0.2:0", "127.0.0.1:8080,[::1]:", "127.0.0.1:8080,127.0.0.2:00"} {
		if _, err := ParseHTTPAddrs(bad); err == nil || !strings.Contains(err.Error(), "fixed port") {
			t.Errorf("%q: err = %v, want a refusal naming the fixed port", bad, err)
		}
	}
	for _, good := range []string{"127.0.0.1:0", "127.0.0.1:8080", "127.0.0.1:8080,[::1]:8080"} {
		if _, err := ParseHTTPAddrs(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}
