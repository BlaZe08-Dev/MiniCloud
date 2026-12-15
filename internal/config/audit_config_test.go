package config_test

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

// TestConfig_AuditRetention (ADR-0025 Section 9.2, OD-44 C): unset, empty and 0 keep forever; 24h and
// more start with that value; below 24h, negative or unparsable refuse startup with a message naming
// the variable. Read in both auth modes.
func TestConfig_AuditRetention(t *testing.T) {
	for _, mode := range []string{"off", "on"} {
		for _, tc := range []struct {
			val  string // "-": unset
			want time.Duration
			ok   bool
		}{
			{"-", 0, true}, {"", 0, true}, {"0", 0, true}, {"0s", 0, true},
			{"24h", 24 * time.Hour, true}, {"8760h", 8760 * time.Hour, true}, {"1440m", 24 * time.Hour, true},
			{"1h", 0, false}, {"24m", 0, false}, {"23h59m59s", 0, false}, {"1ns", 0, false},
			{"-24h", 0, false}, {"-1s", 0, false}, {"forever", 0, false}, {"24", 0, false},
		} {
			setAuth(t, mode, mode == "on")
			t.Setenv("MINICLOUD_AUDIT_RETENTION", tc.val)
			if tc.val == "-" {
				os.Unsetenv("MINICLOUD_AUDIT_RETENTION") // t.Setenv above restores it
			}
			cfg, err := config.LoadCoordinatorConfig()
			switch {
			case tc.ok && (err != nil || cfg.AuditRetention != tc.want):
				t.Errorf("%s %q: cfg %v err %v, want %v", mode, tc.val, cfg, err, tc.want)
			case !tc.ok && (err == nil || !strings.Contains(err.Error(), "MINICLOUD_AUDIT_RETENTION")):
				t.Errorf("%s %q: err = %v, want a refusal naming MINICLOUD_AUDIT_RETENTION", mode, tc.val, err)
			}
		}
	}
	if config.MinAuditRetention != 24*time.Hour {
		t.Fatalf("MinAuditRetention = %v, want the ADR placeholder 24h", config.MinAuditRetention)
	}
}
