package config

import (
	"strings"
	"testing"
)

func TestConfig_Limits_DefaultsAndValidation(t *testing.T) {
	t.Run("defaults", func(t *testing.T) {
		assignmentEnv(t, nil)
		cfg, err := LoadCoordinatorConfig()
		if err != nil {
			t.Fatalf("LoadCoordinatorConfig: %v", err)
		}
		if cfg.RateLimitRPS != DefaultRateLimitRPS {
			t.Fatalf("RateLimitRPS = %d, want %d", cfg.RateLimitRPS, DefaultRateLimitRPS)
		}
		if cfg.RateLimitBurst != DefaultRateLimitBurst {
			t.Fatalf("RateLimitBurst = %d, want %d", cfg.RateLimitBurst, DefaultRateLimitBurst)
		}
		if cfg.ClientMaxOpenJobs != DefaultClientMaxOpenJobs {
			t.Fatalf("ClientMaxOpenJobs = %d, want %d", cfg.ClientMaxOpenJobs, DefaultClientMaxOpenJobs)
		}
		if cfg.GlobalMaxOpenJobs != DefaultGlobalMaxOpenJobs {
			t.Fatalf("GlobalMaxOpenJobs = %d, want %d", cfg.GlobalMaxOpenJobs, DefaultGlobalMaxOpenJobs)
		}
		if cfg.MaxConns != DefaultMaxConns {
			t.Fatalf("MaxConns = %d, want %d", cfg.MaxConns, DefaultMaxConns)
		}
	})

	vars := []struct {
		key  string
		pick func(*CoordinatorConfig) int
	}{
		{"MINICLOUD_RATE_LIMIT_RPS", func(c *CoordinatorConfig) int { return c.RateLimitRPS }},
		{"MINICLOUD_RATE_LIMIT_BURST", func(c *CoordinatorConfig) int { return c.RateLimitBurst }},
		{"MINICLOUD_CLIENT_MAX_OPEN_JOBS", func(c *CoordinatorConfig) int { return c.ClientMaxOpenJobs }},
		{"MINICLOUD_GLOBAL_MAX_OPEN_JOBS", func(c *CoordinatorConfig) int { return c.GlobalMaxOpenJobs }},
		{"MINICLOUD_MAX_CONNS", func(c *CoordinatorConfig) int { return c.MaxConns }},
	}

	for _, v := range vars {
		t.Run(v.key+"/override", func(t *testing.T) {
			assignmentEnv(t, map[string]string{v.key: "42"})
			cfg, err := LoadCoordinatorConfig()
			if err != nil {
				t.Fatalf("LoadCoordinatorConfig(%s=42): %v", v.key, err)
			}
			if got := v.pick(cfg); got != 42 {
				t.Fatalf("%s = %d, want 42", v.key, got)
			}
		})
		for _, bad := range []string{"0", "-5", "abc"} {
			t.Run(v.key+"/invalid_"+bad, func(t *testing.T) {
				assignmentEnv(t, map[string]string{v.key: bad})
				_, err := LoadCoordinatorConfig()
				if err == nil || !strings.Contains(err.Error(), v.key) {
					t.Fatalf("%s=%q: err = %v, want error naming %s", v.key, bad, err, v.key)
				}
			})
		}
	}
}
