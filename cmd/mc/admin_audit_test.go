package main

import (
	"strings"
	"testing"
)

// TestMC_AdminAudit (ADR-0025 Sections 9.1 and 5.4): mc admin audit lists the audit events newest first
// with actor and target; --limit bounds the list; bad --since and --limit are refused before any
// request; a client without admin is refused by the coordinator (403).
func TestMC_AdminAudit(t *testing.T) {
	url, caFile, adminFile := authCoordinator(t)
	t.Setenv("MINICLOUD_COORDINATOR_URL", url)
	t.Setenv("MINICLOUD_CA_FILE", caFile)
	t.Setenv("MINICLOUD_TOKEN", "")
	t.Setenv("MINICLOUD_TOKEN_FILE", adminFile)

	if _, errs, code := run(t, handleAdmin, "client", "create", "ci"); code != 0 {
		t.Fatalf("client create: %q", errs)
	}
	tok, errs, code := run(t, handleAdmin, "token", "create", "--client", "ci")
	if code != 0 {
		t.Fatalf("token create: %q", errs)
	}
	out, errs, code := run(t, handleAdmin, "audit", "--since", "1h")
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if code != 0 || len(lines) < 3 || !strings.HasPrefix(lines[0], "AT") || !strings.Contains(lines[1], "token.created") ||
		!strings.Contains(lines[2], "client.created") || !strings.Contains(lines[2], "client:") || strings.Contains(out, "mct_") {
		t.Fatalf("audit: %d %q %q", code, out, errs)
	}
	if out, _, code := run(t, handleAdmin, "audit", "--limit", "1"); code != 0 || strings.Count(strings.TrimSpace(out), "\n") != 1 {
		t.Fatalf("--limit 1: %d %q", code, out)
	}
	for _, args := range [][]string{{"audit", "--limit", "0"}, {"audit", "--limit", "1001"}, {"audit", "--since", "-1h"}, {"audit", "extra"}} {
		if _, _, code := run(t, handleAdmin, args...); code == 0 {
			t.Fatalf("%v accepted", args)
		}
	}
	t.Setenv("MINICLOUD_TOKEN_FILE", "") // MINICLOUD_TOKEN is used only without a token file
	t.Setenv("MINICLOUD_TOKEN", strings.TrimSpace(tok))
	if _, errs, code := run(t, handleAdmin, "audit"); code == 0 || !strings.Contains(errs, "403") {
		t.Fatalf("non-admin: %d %q", code, errs)
	}

	// V3-5i: audit:read scope, --after-id, and --json.
	t.Setenv("MINICLOUD_TOKEN", "")
	t.Setenv("MINICLOUD_TOKEN_FILE", adminFile)
	if _, errs, code := run(t, handleAdmin, "client", "create", "auditor", "--scopes", "audit:read"); code != 0 {
		t.Fatalf("auditor client create: %q", errs)
	}
	audTok, errs, code := run(t, handleAdmin, "token", "create", "--client", "auditor")
	if code != 0 {
		t.Fatalf("auditor token create: %q", errs)
	}
	t.Setenv("MINICLOUD_TOKEN_FILE", "")
	t.Setenv("MINICLOUD_TOKEN", strings.TrimSpace(audTok))
	out, errs, code = run(t, handleAdmin, "audit", "--after-id", "0", "--limit", "2", "--json")
	if code != 0 || !strings.Contains(out, `"events":[`) || !strings.Contains(out, `"admin.bootstrap"`) {
		t.Fatalf("audit --after-id 0 --json: %d %q %q", code, out, errs)
	}
	if _, _, code := run(t, handleAdmin, "audit", "--after-id", "-1"); code == 0 {
		t.Fatal("--after-id -1 accepted")
	}
}
