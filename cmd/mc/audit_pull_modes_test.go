package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
)

// TestAuditPull_FileModes (V3-5i-audit, ADR-0028 Section 20.2): the audit directory is 0700 and every
// file the puller writes (month file, reset file, state.json, active_file, .lock) is 0600, even when the
// caller's umask is permissive.
func TestAuditPull_FileModes(t *testing.T) {
	mcBin := buildMCForPullTest(t)
	ca := pkitest.NewCA(t, time.Now())
	dir := t.TempDir()
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	c := startPullTestCoord(t, dir, ca, caF)

	auditDir := filepath.Join(t.TempDir(), "audit")
	if out, code := runPuller(t, c, mcBin, auditDir); code != 0 {
		t.Fatalf("pull: %d %s", code, out)
	}
	if out, code := runPuller(t, c, mcBin, auditDir, "--reset-cursor", "0"); code != 0 {
		t.Fatalf("reset: %d %s", code, out)
	}
	st, err := os.Stat(auditDir)
	if err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("audit dir: %v %v, want 0700", st.Mode(), err)
	}
	ents, err := os.ReadDir(auditDir)
	if err != nil || len(ents) < 5 {
		t.Fatalf("entries %v %v, want month file, reset file, cursor, anchor, active_file", ents, err)
	}
	for _, en := range ents {
		info, err := en.Info()
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v, want 0600", en.Name(), info.Mode().Perm())
		}
	}
}
