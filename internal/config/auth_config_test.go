package config_test

import (
	"os"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

var tlsKeys = []string{"MINICLOUD_TLS_CERT_FILE", "MINICLOUD_TLS_KEY_FILE", "MINICLOUD_TLS_CLIENT_CA_FILE", "MINICLOUD_CA_KEY_FILE"}

// setAuth sets MINICLOUD_AUTH_MODE (unset when mode is "-") and the four TLS file settings
// (presence only; LoadCoordinatorConfig does not read the files).
func setAuth(t *testing.T, mode string, files bool) {
	t.Helper()
	clearEnv()
	t.Setenv("MINICLOUD_AUTH_MODE", mode)
	if mode == "-" {
		os.Unsetenv("MINICLOUD_AUTH_MODE") // t.Setenv above restores it
	}
	for _, k := range tlsKeys {
		t.Setenv(k, "")
		if files {
			t.Setenv(k, "/x/"+k)
		}
	}
	if mode == "on" {
		t.Setenv("MINICLOUD_STORAGE_DRIVER", "postgres")
		t.Setenv("MINICLOUD_DATABASE_URL", "postgres://u@127.0.0.1/db")
	}
}

func TestConfig_AuthMode_Values(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
		ok         bool
	}{
		{"-", config.AuthModeOff, true},
		{"", config.AuthModeOff, true},
		{"off", config.AuthModeOff, true},
		{"on", config.AuthModeOn, true},
		{"ON", "", false},
		{"Off", "", false},
		{"true", "", false},
		{"1", "", false},
		{" on", "", false},
		{"tls", "", false},
	} {
		setAuth(t, tc.mode, true)
		cfg, err := config.LoadCoordinatorConfig()
		if tc.ok != (err == nil) {
			t.Errorf("mode %q: err = %v, want ok=%v", tc.mode, err, tc.ok)
			continue
		}
		if err != nil && !strings.Contains(err.Error(), "MINICLOUD_AUTH_MODE must be") {
			t.Errorf("mode %q: err = %v", tc.mode, err)
		}
		if tc.ok && cfg.AuthMode != tc.want {
			t.Errorf("mode %q: AuthMode = %q, want %q", tc.mode, cfg.AuthMode, tc.want)
		}
	}
}

// TestConfig_AuthMode_Address: OD-40 A. off refuses every address that is not a literal loopback IP
// (host names are not resolved, so localhost is refused too, as ADR-0022 Section 4.4 decides). on
// accepts every address since V3-2c (every route checks a credential; the V3-2a interim loopback rule
// is gone). Loopback starts in both.
func TestConfig_AuthMode_Address(t *testing.T) {
	for _, mode := range []string{"off", "on"} {
		for _, tc := range []struct {
			addr string
			ok   bool
		}{
			{"127.0.0.1:8080", true},
			{"127.0.0.2:1", true},
			{"[::1]:8080", true},
			{"0.0.0.0:8080", false},
			{"[::]:8080", false},
			{":8080", false},
			{"192.168.1.5:8080", false},
			{"10.0.0.1:8080", false},
			{"localhost:8080", false},
			{"example.com:8080", false},
			{"127.0.0.1", false},
		} {
			setAuth(t, mode, true)
			t.Setenv("MINICLOUD_HTTP_ADDR", tc.addr)
			cfg, err := config.LoadCoordinatorConfig()
			want := tc.ok || mode == "on"
			if want != (err == nil) {
				t.Errorf("mode %s addr %q: err = %v, want ok=%v", mode, tc.addr, err, want)
				continue
			}
			if err != nil && !strings.Contains(err.Error(), "MINICLOUD_HTTP_ADDR") {
				t.Errorf("mode %s addr %q: message does not name MINICLOUD_HTTP_ADDR: %v", mode, tc.addr, err)
			}
			if err == nil && cfg.NodeLocalOnly != tc.ok {
				t.Errorf("mode %s addr %q: NodeLocalOnly %v", mode, tc.addr, cfg.NodeLocalOnly)
			}
		}
	}
}

// TestConfig_AuthMode_OnNeedsPostgres (F-V3-2b-audit-1): on with the memory driver (explicit or the
// default) is refused with a message naming MINICLOUD_STORAGE_DRIVER; postgres starts (control); off
// with memory starts.
func TestConfig_AuthMode_OnNeedsPostgres(t *testing.T) {
	setAuth(t, "on", true)
	if _, err := config.LoadCoordinatorConfig(); err != nil {
		t.Fatalf("control: %v", err)
	}
	for _, driver := range []string{"memory", ""} {
		setAuth(t, "on", true)
		t.Setenv("MINICLOUD_STORAGE_DRIVER", driver)
		if _, err := config.LoadCoordinatorConfig(); err == nil || !strings.Contains(err.Error(), "MINICLOUD_STORAGE_DRIVER=postgres") {
			t.Errorf("driver %q: err = %v, want the postgres refusal", driver, err)
		}
	}
	setAuth(t, "off", false)
	t.Setenv("MINICLOUD_STORAGE_DRIVER", "memory")
	if _, err := config.LoadCoordinatorConfig(); err != nil {
		t.Fatalf("off with memory: %v", err)
	}
}

// TestConfig_AuthMode_OnRequiresFiles: each TLS file setting missing alone refuses on; all present
// load (control). off ignores them entirely.
func TestConfig_AuthMode_OnRequiresFiles(t *testing.T) {
	setAuth(t, "on", true)
	cfg, err := config.LoadCoordinatorConfig()
	if err != nil {
		t.Fatalf("control: %v", err)
	}
	if cfg.TLSCertFile != "/x/MINICLOUD_TLS_CERT_FILE" || cfg.TLSKeyFile != "/x/MINICLOUD_TLS_KEY_FILE" ||
		cfg.TLSClientCAFile != "/x/MINICLOUD_TLS_CLIENT_CA_FILE" || cfg.CAKeyFile != "/x/MINICLOUD_CA_KEY_FILE" {
		t.Fatalf("file settings not loaded: %+v", cfg)
	}
	for _, missing := range tlsKeys {
		setAuth(t, "on", true)
		t.Setenv(missing, "")
		_, err := config.LoadCoordinatorConfig()
		if err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("%s missing: err = %v, want a refusal naming it", missing, err)
		}
	}
	setAuth(t, "off", false)
	if _, err := config.LoadCoordinatorConfig(); err != nil {
		t.Fatalf("off without TLS files: %v", err)
	}
}

func TestConfig_Worker_CAFile(t *testing.T) {
	t.Setenv("MINICLOUD_CA_FILE", "")
	cfg, err := config.LoadWorkerConfig()
	if err != nil || cfg.CAFile != "" {
		t.Fatalf("unset: %v %q", err, cfg.CAFile)
	}
	t.Setenv("MINICLOUD_CA_FILE", "/etc/minicloud/ca.crt")
	if cfg, err = config.LoadWorkerConfig(); err != nil || cfg.CAFile != "/etc/minicloud/ca.crt" {
		t.Fatalf("set: %v %q", err, cfg.CAFile)
	}
}
