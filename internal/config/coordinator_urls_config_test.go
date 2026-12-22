package config_test

import (
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

// TestLoadWorkerConfig_CoordinatorURLList (ADR-0028 RA-6): one URL loads as before, http included;
// a list is trimmed; an empty entry, a repeat or an http entry in a list stops the worker at startup.
func TestLoadWorkerConfig_CoordinatorURLList(t *testing.T) {
	for _, tc := range []struct{ in, want, err string }{
		{"http://127.0.0.1:8080", "http://127.0.0.1:8080", ""},
		{" https://10.0.0.5:8443 , https://coord.vpn.example:8443", "https://10.0.0.5:8443,https://coord.vpn.example:8443", ""},
		{"https://10.0.0.5:8443,", "", "entry 2 is empty"},
		{"https://a:8443,https://a:8443", "", "repeats"},
		{"https://a:8443,http://127.0.0.1:8080", "", "must be https"},
	} {
		t.Setenv("MINICLOUD_COORDINATOR_URL", tc.in)
		cfg, err := config.LoadWorkerConfig()
		if tc.err != "" {
			if err == nil || !strings.Contains(err.Error(), tc.err) || !strings.Contains(err.Error(), "MINICLOUD_COORDINATOR_URL") {
				t.Errorf("%q: err = %v, want %q naming the setting", tc.in, err, tc.err)
			}
			continue
		}
		if err != nil || cfg.CoordinatorURL != tc.want {
			t.Errorf("%q: got %+v, %v; want %q", tc.in, cfg, err, tc.want)
		}
	}
}
