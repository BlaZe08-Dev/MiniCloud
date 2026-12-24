package pki_test

import (
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
)

// FuzzParseCoordinatorURLs fuzzes pki.ParseCoordinatorURLs across single URLs, ordered lists,
// IPv6 literals, credentials, ports, and arbitrary bytes. Seeds stay as normal regression tests in
// `go test` (RISK-REGISTER-1 Section 2b).
func FuzzParseCoordinatorURLs(f *testing.F) {
	seeds := []string{
		"",
		"http://127.0.0.1:8080",
		"https://[::1]:8443",
		"https://[::1]:8443, https://[2001:db8::1]:8443",
		"https://[::1],https://[::1]:443",
		"https://[::1],https://[::1]:8443",
		"https://[::1]:,https://b",
		"https://::1:8443,https://b:8443",
		"HTTPS://a:8443 , https://b:8443",
		"https://user:pass@a:8443,https://b:8443",
		"https://a:8443/path,https://b:8443",
		"https://a:8443?q=1,https://b:8443",
		"https://a:8443#frag,https://b:8443",
		"https://a:8443,http://127.0.0.1:8080",
		"https://a:8443,",
		",https://a:8443",
		"https://a:8443,https://a:8443",
		"https://[::1]:8443,https://[0:0:0:0:0:0:0:1]:8443",
		"https://[2001:DB8::1]:8443,https://[2001:db8::1]:8443",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	f.Fuzz(func(t *testing.T, raw string) {
		urls, err := pki.ParseCoordinatorURLs(raw)
		if err != nil {
			return
		}
		if len(urls) == 0 {
			t.Fatalf("ParseCoordinatorURLs(%q) returned empty slice without error", raw)
		}
		if len(urls) > 1 {
			for i, u := range urls {
				if !strings.HasPrefix(u, "https://") {
					t.Fatalf("ParseCoordinatorURLs(%q)[%d] = %q does not start with https://", raw, i, u)
				}
			}
		}
	})
}
