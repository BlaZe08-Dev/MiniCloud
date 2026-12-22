package config_test

import (
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

// TestAuditHTTPAddr_OffCannotBeBypassed (V3-5h1-audit item 4): in off mode every list that holds
// any non-loopback, wildcard, host-name or unparsable entry, wherever it stands, is refused; lists
// of loopback IPs only load.
func TestAuditHTTPAddr_OffCannotBeBypassed(t *testing.T) {
	for _, raw := range []string{
		"127.0.0.1:8080,0.0.0.0:8081",
		"0.0.0.0:8081,127.0.0.1:8080",
		"127.0.0.1:8080,[::]:8081",
		"127.0.0.1:8080,:8081",
		"127.0.0.1:8080,localhost:8081",
		"127.0.0.1:8080,127.0.0.1.nip.io:8081",
		"127.0.0.1:8080,[::1%lo]:8081",
		"127.0.0.1:8080,[::ffff:0.0.0.0]:8081",
		"127.0.0.1:8080,192.168.1.25:8081",
		"127.0.0.1:8080,127.0.0.1",
		"127.0.0.1:8080,[::1]:8081,10.0.0.5:8082",
	} {
		setAuth(t, "off", true)
		t.Setenv("MINICLOUD_HTTP_ADDR", raw)
		if _, err := config.LoadCoordinatorConfig(); err == nil || !strings.Contains(err.Error(), "allows only a loopback IP address") {
			t.Errorf("off with %q: err = %v, want the loopback refusal", raw, err)
		}
	}
	for _, raw := range []string{"127.0.0.1:8080,[::1]:8081", "127.0.0.2:8080, 127.0.0.1:8080", "[::ffff:127.0.0.1]:8080,127.0.0.1:8081"} {
		setAuth(t, "off", true)
		t.Setenv("MINICLOUD_HTTP_ADDR", raw)
		cfg, err := config.LoadCoordinatorConfig()
		if err != nil || !cfg.NodeLocalOnly {
			t.Errorf("off with %q: cfg %+v err %v, want loaded and local-only", raw, cfg, err)
		}
	}
}
