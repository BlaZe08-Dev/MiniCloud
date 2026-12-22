package config_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

func TestConfig_HTTPAddr_ListTable(t *testing.T) {
	cases := []struct {
		name      string
		mode      string
		raw       string
		wantAddrs []string
		wantLocal bool
		wantErr   string
	}{
		{
			name:      "single_ipv4_loopback_off",
			mode:      "off",
			raw:       "127.0.0.1:8080",
			wantAddrs: []string{"127.0.0.1:8080"},
			wantLocal: true,
		},
		{
			name:      "two_loopback_ipv4_and_ipv6_off",
			mode:      "off",
			raw:       "127.0.0.1:8080,[::1]:8081",
			wantAddrs: []string{"127.0.0.1:8080", "[::1]:8081"},
			wantLocal: true,
		},
		{
			name:      "three_loopback_with_spaces_off",
			mode:      "off",
			raw:       " 127.0.0.1:8080 , 127.0.0.2:8081 , [::1]:8082 ",
			wantAddrs: []string{"127.0.0.1:8080", "127.0.0.2:8081", "[::1]:8082"},
			wantLocal: true,
		},
		{
			name:      "two_non_loopback_on",
			mode:      "on",
			raw:       "10.0.0.5:8443, 10.8.0.1:8443",
			wantAddrs: []string{"10.0.0.5:8443", "10.8.0.1:8443"},
			wantLocal: false,
		},
		{
			name:      "three_mixed_ipv4_ipv6_on",
			mode:      "on",
			raw:       "10.0.0.5:8443, [fd00::1]:8443, 127.0.0.1:8443",
			wantAddrs: []string{"10.0.0.5:8443", "[fd00::1]:8443", "127.0.0.1:8443"},
			wantLocal: false,
		},
		{
			name:    "mixed_loopback_and_non_loopback_off_refused",
			mode:    "off",
			raw:     "127.0.0.1:8080,10.0.0.5:8080",
			wantErr: "MINICLOUD_AUTH_MODE=off allows only a loopback IP address",
		},
		{
			name:    "mixed_loopback_and_localhost_off_refused",
			mode:    "off",
			raw:     "127.0.0.1:8080,localhost:8081",
			wantErr: "MINICLOUD_AUTH_MODE=off allows only a loopback IP address",
		},
		{
			name:    "empty_middle_entry_refused",
			mode:    "on",
			raw:     "10.0.0.5:8443,,10.8.0.1:8443",
			wantErr: "MINICLOUD_HTTP_ADDR contains an empty entry",
		},
		{
			name:    "empty_space_entry_refused",
			mode:    "on",
			raw:     "10.0.0.5:8443, ,10.8.0.1:8443",
			wantErr: "MINICLOUD_HTTP_ADDR contains an empty entry",
		},
		{
			name:    "leading_comma_refused",
			mode:    "off",
			raw:     ",127.0.0.1:8080",
			wantErr: "MINICLOUD_HTTP_ADDR contains an empty entry",
		},
		{
			name:    "trailing_comma_refused",
			mode:    "off",
			raw:     "127.0.0.1:8080,",
			wantErr: "MINICLOUD_HTTP_ADDR contains an empty entry",
		},
		{
			name:    "duplicate_address_refused",
			mode:    "on",
			raw:     "10.0.0.5:8443,10.0.0.5:8443",
			wantErr: "MINICLOUD_HTTP_ADDR contains duplicate address",
		},
		{
			name:    "duplicate_address_with_spaces_refused",
			mode:    "off",
			raw:     "127.0.0.1:8080, 127.0.0.1:8080",
			wantErr: "MINICLOUD_HTTP_ADDR contains duplicate address",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setAuth(t, tc.mode, true)
			t.Setenv("MINICLOUD_HTTP_ADDR", tc.raw)
			cfg, err := config.LoadCoordinatorConfig()
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want substring %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected err: %v", err)
			}
			if !reflect.DeepEqual(cfg.HTTPAddrs, tc.wantAddrs) {
				t.Errorf("HTTPAddrs = %v, want %v", cfg.HTTPAddrs, tc.wantAddrs)
			}
			if cfg.NodeLocalOnly != tc.wantLocal {
				t.Errorf("NodeLocalOnly = %v, want %v", cfg.NodeLocalOnly, tc.wantLocal)
			}
		})
	}
}
