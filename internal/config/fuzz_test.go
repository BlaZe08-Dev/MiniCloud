package config_test

import (
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
)

// FuzzParseHTTPAddrs fuzzes config.ParseHTTPAddrs across single addresses, lists, IPv6 literals,
// whitespace, ports, and arbitrary bytes. Seeds stay as normal regression tests in `go test`
// (RISK-REGISTER-1 Section 2b).
func FuzzParseHTTPAddrs(f *testing.F) {
	seeds := []string{
		"",
		"127.0.0.1:8080",
		"127.0.0.1:0",
		"[::1]:8080",
		"[::1]:0",
		"[::1]:",
		"127.0.0.1:8080,[::1]:8081",
		" 10.0.0.5:8443 , [fd00::1]:8443 , 127.0.0.1:8443 ",
		"127.0.0.1:8080,127.0.0.1:8080",
		"127.0.0.1:8080,,127.0.0.2:8080",
		",127.0.0.1:8080",
		"127.0.0.1:8080,",
		"::",
		"::1:8080",
		"[::1%lo]:8080",
		"[::ffff:127.0.0.1]:8080",
		"localhost:8080",
		"0.0.0.0:0",
		"127.0.0.1:0,127.0.0.2:8080",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		addrs, err := config.ParseHTTPAddrs(raw)
		if err != nil {
			return
		}
		if len(addrs) == 0 {
			t.Fatalf("ParseHTTPAddrs(%q) returned empty slice without error", raw)
		}
		seen := make(map[string]bool, len(addrs))
		for _, a := range addrs {
			if a == "" || strings.TrimSpace(a) != a {
				t.Fatalf("ParseHTTPAddrs(%q) returned untrimmed/empty entry %q", raw, a)
			}
			if seen[a] {
				t.Fatalf("ParseHTTPAddrs(%q) returned duplicate entry %q", raw, a)
			}
			seen[a] = true
			if len(addrs) > 1 && config.IsRandomPort(a) {
				t.Fatalf("ParseHTTPAddrs(%q) accepted random port %q in list", raw, a)
			}
		}
	})
}
