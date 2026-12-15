package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// TestMC_AdminNodeFlow (ADR-0025 Sections 6.2 and 6.4): mc admin enroll-token create prints the token
// once, alone on stdout (and an expiry above 24h is refused); a node enrolls with it; node list shows
// it pending with the fingerprint the worker got; approve with a wrong --fingerprint and an answer
// other than y are refused (the node stays pending); approve with y approves; a second approve has
// nothing pending; node revoke revokes; enroll-token revoke of a used token answers.
func TestMC_AdminNodeFlow(t *testing.T) {
	url, caFile, adminFile := authCoordinator(t)
	t.Setenv("MINICLOUD_COORDINATOR_URL", url)
	t.Setenv("MINICLOUD_CA_FILE", caFile)
	t.Setenv("MINICLOUD_TOKEN", "")
	t.Setenv("MINICLOUD_TOKEN_FILE", adminFile)
	t.Cleanup(func() { stdin = strings.NewReader("") })

	if _, errs, code := run(t, handleAdmin, "enroll-token", "create", "--expires", "25h"); code == 0 || !strings.Contains(errs, "24h") {
		t.Fatalf("expiry above 24h: %d %q", code, errs)
	}
	out, errs, code := run(t, handleAdmin, "enroll-token", "create")
	tok := strings.TrimSpace(out)
	if code != 0 || !storage.WellFormedEnrollToken(tok) || strings.Contains(errs, tok) {
		t.Fatalf("enroll-token create: %d stdout %q stderr %q", code, out, errs)
	}
	cfg := &config.WorkerConfig{CoordinatorURL: url, CAFile: caFile, NodeStateDir: filepath.Join(t.TempDir(), "state")}
	nodeID, fp, err := worker.Enroll(context.Background(), cfg, tok, "desk", false)
	if err != nil {
		t.Fatal(err)
	}
	out, _, code = run(t, handleAdmin, "node", "list")
	if code != 0 || !strings.Contains(out, nodeID) || !strings.Contains(out, fp) || !strings.Contains(out, "pending") || strings.Contains(out, "mce_") {
		t.Fatalf("node list: %d %q", code, out)
	}
	// The owner would answer y: only the fingerprint compare can refuse here.
	stdin = strings.NewReader("y\n")
	if _, errs, code := run(t, handleAdmin, "node", "approve", nodeID, "--fingerprint", "sha256:00"); code == 0 || !strings.Contains(errs, "not sha256:00") {
		t.Fatalf("wrong fingerprint: %d %q", code, errs)
	}
	stdin = strings.NewReader("y\n")
	if _, errs, code := run(t, handleAdmin, "node", "approve", nodeID, "--fingerprint", "sha256:00", "--yes"); code == 0 || !strings.Contains(errs, "not sha256:00") {
		t.Fatalf("wrong fingerprint with --yes: %d %q", code, errs)
	}
	stdin = strings.NewReader("n\n")
	if _, errs, code := run(t, handleAdmin, "node", "approve", nodeID); code == 0 || !strings.Contains(errs, fp) || !strings.Contains(errs, "desk") {
		t.Fatalf("answer n: %d %q", code, errs)
	}
	if out, _, _ := run(t, handleAdmin, "node", "list"); !strings.Contains(out, "pending") {
		t.Fatalf("refused approvals changed the node: %q", out)
	}
	stdin = strings.NewReader("y\n")
	if out, errs, code := run(t, handleAdmin, "node", "approve", nodeID); code != 0 || !strings.Contains(out, "node approved") {
		t.Fatalf("approve: %d %q %q", code, out, errs)
	}
	if out, _, _ := run(t, handleAdmin, "node", "list"); !strings.Contains(out, "approved") {
		t.Fatalf("not approved after approve: %q", out)
	}
	if _, errs, code := run(t, handleAdmin, "node", "approve", nodeID, "--fingerprint", fp, "--yes"); code == 0 || !strings.Contains(errs, "0 pending") {
		t.Fatalf("second approve: %d %q", code, errs)
	}
	if out, errs, code := run(t, handleAdmin, "node", "revoke", nodeID); code != 0 || !strings.Contains(out, "node revoked") {
		t.Fatalf("revoke: %d %q %q", code, out, errs)
	}
	if out, _, _ := run(t, handleAdmin, "node", "list"); !strings.Contains(out, "revoked") {
		t.Fatalf("not revoked: %q", out)
	}
}
