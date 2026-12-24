package config_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

// TestLoadWorkerConfig_CoordinatorURLList_IPv6 covers IPv6 literals in MINICLOUD_COORDINATOR_URL
// (single URL and ordered lists; RISK-REGISTER-1 R-22).
func TestLoadWorkerConfig_CoordinatorURLList_IPv6(t *testing.T) {
	cases := []struct {
		name    string
		in      string
		want    string
		wantErr string
	}{
		{
			name: "single_http_ipv6_loopback",
			in:   "http://[::1]:8080",
			want: "http://[::1]:8080",
		},
		{
			name: "single_https_ipv6_loopback",
			in:   "https://[::1]:8443",
			want: "https://[::1]:8443",
		},
		{
			name: "list_ipv6_and_ipv4_trimmed",
			in:   " https://[::1]:8443 , https://[fd00::1]:8443 , https://10.0.0.5:8443 ",
			want: "https://[::1]:8443,https://[fd00::1]:8443,https://10.0.0.5:8443",
		},
		{
			name: "list_ipv6_default_port_and_custom_port",
			in:   "https://[::1],https://[::1]:8443",
			want: "https://[::1],https://[::1]:8443",
		},
		{
			name:    "list_ipv6_http_mixed_refused",
			in:      "https://[::1]:8443,http://[::1]:8080",
			wantErr: "must be https",
		},
		{
			name:    "list_ipv6_duplicate_refused",
			in:      "https://[::1]:8443,https://[::1]:8443",
			wantErr: "repeats",
		},
		{
			name:    "list_ipv6_duplicate_default_port_refused",
			in:      "https://[::1],https://[::1]:443",
			wantErr: "repeats",
		},
		{
			name:    "list_ipv6_empty_port_refused",
			in:      "https://[::1]:,https://[fd00::1]:8443",
			wantErr: "must be https",
		},
		{
			name:    "list_ipv6_unbracketed_refused",
			in:      "https://::1:8443,https://[fd00::1]:8443",
			wantErr: "must be https",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("MINICLOUD_COORDINATOR_URL", tc.in)
			cfg, err := config.LoadWorkerConfig()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), "MINICLOUD_COORDINATOR_URL") {
					t.Fatalf("in=%q: err=%v, want substring %q and MINICLOUD_COORDINATOR_URL", tc.in, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("in=%q: unexpected err=%v", tc.in, err)
			}
			if cfg.CoordinatorURL != tc.want {
				t.Errorf("in=%q: got %q, want %q", tc.in, cfg.CoordinatorURL, tc.want)
			}
		})
	}
}

// TestLoadCoordinatorConfig_HTTPAddr_IPv6 covers single and list IPv6 literals in
// MINICLOUD_HTTP_ADDR across auth modes off and on (RISK-REGISTER-1 R-22).
func TestLoadCoordinatorConfig_HTTPAddr_IPv6(t *testing.T) {
	cases := []struct {
		name      string
		mode      string
		raw       string
		wantAddrs []string
		wantLocal bool
		wantErr   string
	}{
		{
			name:      "single_ipv6_loopback_off",
			mode:      "off",
			raw:       "[::1]:8080",
			wantAddrs: []string{"[::1]:8080"},
			wantLocal: true,
		},
		{
			name:      "single_ipv6_loopback_port0_off",
			mode:      "off",
			raw:       "[::1]:0",
			wantAddrs: []string{"[::1]:0"},
			wantLocal: true,
		},
		{
			name:      "list_ipv6_then_ipv4_loopback_off",
			mode:      "off",
			raw:       "[::1]:8080, 127.0.0.1:8080",
			wantAddrs: []string{"[::1]:8080", "127.0.0.1:8080"},
			wantLocal: true,
		},
		{
			name:    "single_ipv6_non_loopback_off_refused",
			mode:    "off",
			raw:     "[2001:db8::1]:8443",
			wantErr: "MINICLOUD_AUTH_MODE=off allows only a loopback IP address",
		},
		{
			name:      "single_ipv6_non_loopback_on",
			mode:      "on",
			raw:       "[2001:db8::1]:8443",
			wantAddrs: []string{"[2001:db8::1]:8443"},
			wantLocal: false,
		},
		{
			name:    "single_ipv6_empty_port_off_refused",
			mode:    "off",
			raw:     "[::1]:",
			wantErr: "needs a fixed port",
		},
		{
			name:    "list_ipv6_port0_on_refused",
			mode:    "on",
			raw:     "[::1]:0,127.0.0.1:8443",
			wantErr: "needs a fixed port",
		},
		{
			name:    "list_ipv6_duplicate_refused",
			mode:    "on",
			raw:     "[::1]:8443,[::1]:8443",
			wantErr: "duplicate address",
		},
		{
			name:    "unbracketed_ipv6_off_refused",
			mode:    "off",
			raw:     "::1:8080",
			wantErr: "MINICLOUD_AUTH_MODE=off allows only a loopback IP address",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setAuth(t, tc.mode, true)
			t.Setenv("MINICLOUD_HTTP_ADDR", tc.raw)
			cfg, err := config.LoadCoordinatorConfig()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("mode=%s raw=%q: err=%v, want substring %q", tc.mode, tc.raw, err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("mode=%s raw=%q: unexpected err=%v", tc.mode, tc.raw, err)
			}
			if !reflect.DeepEqual(cfg.HTTPAddrs, tc.wantAddrs) {
				t.Errorf("HTTPAddrs=%v, want %v", cfg.HTTPAddrs, tc.wantAddrs)
			}
			if cfg.NodeLocalOnly != tc.wantLocal {
				t.Errorf("NodeLocalOnly=%v, want %v", cfg.NodeLocalOnly, tc.wantLocal)
			}
		})
	}
}
