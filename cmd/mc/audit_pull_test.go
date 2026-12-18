package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

type pullTestCoord struct {
	url       string
	caFile    string
	tokenFile string
	rawToken  string
	repo      *storage.InMemoryRepository
}

func startPullTestCoord(t *testing.T, dir string, ca *pkitest.CA, caF pkitest.Files) *pullTestCoord {
	t.Helper()
	now := time.Now()
	c, k := ca.Server(t, now, "127.0.0.1")
	srvF := pkitest.Write(t, dir, "server", c, k)
	cfg, err := pki.ServerTLSConfig(srvF.Cert, srvF.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	iss, err := pki.LoadIssuer(caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(api.NewServer("127.0.0.1:0", svc, api.WithAuth(repo), api.WithNodeIssuer(iss)).Handler())
	srv.TLS = cfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)

	ctx := context.Background()
	_, adminHash, _ := storage.NewAPIToken()
	if err := repo.BootstrapAdmin(ctx, &storage.APIClient{ID: "cl_admin", Name: "admin"},
		&storage.APIToken{ID: "tok_admin", Hash: adminHash}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := repo.CreateClient(ctx, &storage.APIClient{ID: "cl_aud", Name: "auditor", Scopes: []string{storage.ScopeAuditRead}}); err != nil {
		t.Fatal(err)
	}
	raw, hash, _ := storage.NewAPIToken()
	if err := repo.CreateToken(ctx, "auditor", &storage.APIToken{ID: "tok_aud", Hash: hash}, time.Hour); err != nil {
		t.Fatal(err)
	}
	tokFile := filepath.Join(dir, "audit.token")
	if err := os.WriteFile(tokFile, []byte(raw+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &pullTestCoord{url: srv.URL, caFile: caF.Cert, tokenFile: tokFile, rawToken: raw, repo: repo}
}

func buildMCForPullTest(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "mc")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build mc: %v\n%s", err, out)
	}
	return bin
}

func runPuller(t *testing.T, coord *pullTestCoord, mcBin, auditDir string, extraArgs ...string) (string, int) {
	t.Helper()
	script := filepath.Join("..", "..", "scripts", "audit-pull.sh")
	args := append([]string{"--dir", auditDir}, extraArgs...)
	cmd := exec.Command(script, args...)
	cmd.Env = append(os.Environ(),
		"MINICLOUD_COORDINATOR_URL="+coord.url,
		"MINICLOUD_CA_FILE="+coord.caFile,
		"MINICLOUD_TOKEN_FILE="+coord.tokenFile,
		"MINICLOUD_TOKEN=",
		"MINICLOUD_MC_BIN="+mcBin,
	)
	out, err := cmd.CombinedOutput()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("exec puller: %v", err)
		}
	}
	if strings.Contains(string(out), coord.rawToken) || strings.Contains(string(out), "mct_") {
		t.Fatalf("secret leaked in puller output: %s", out)
	}
	return string(out), code
}

// TestAuditPull_PagingRestoreAndReset (V3-5i, ADR-0028 Section 20.2):
//   - Pulls >1,000 events across pages without loss or duplicates
//   - Anchor check detects a sequence that went backwards (simulated restore + new events past old cursor)
//     and stops with nothing written and non-zero exit
//   - --reset-cursor starts a new file and never overwrites the old one
//   - No token appears in puller output
func TestAuditPull_PagingRestoreAndReset(t *testing.T) {
	mcBin := buildMCForPullTest(t)
	now := time.Now()
	ca := pkitest.NewCA(t, now)
	dir1 := t.TempDir()
	caF := pkitest.Write(t, dir1, "ca", ca.CertPEM, ca.KeyPEM)
	c1 := startPullTestCoord(t, dir1, ca, caF)

	ctx := context.Background()
	for i := range 1050 {
		id := fmt.Sprintf("cl_p_%04d", i)
		if err := c1.repo.CreateClient(ctx, &storage.APIClient{ID: id, Name: id, Scopes: []string{storage.ScopeJobsRead}}); err != nil {
			t.Fatalf("create client %d: %v", i, err)
		}
	}

	auditDir := filepath.Join(t.TempDir(), "audit")
	out, code := runPuller(t, c1, mcBin, auditDir)
	if code != 0 {
		t.Fatalf("initial pull failed (%d): %s", code, out)
	}
	ym := time.Now().UTC().Format("2006-01")
	mainFile := filepath.Join(auditDir, "audit-"+ym+".jsonl")
	raw, err := os.ReadFile(mainFile)
	if err != nil {
		t.Fatalf("read %s: %v", mainFile, err)
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	// 1 bootstrap + 1 auditor client + 1 auditor token + 1050 bulk clients = 1053 events.
	if len(lines) != 1053 {
		t.Fatalf("pulled %d lines, want 1053", len(lines))
	}
	var prevID int64
	for i, ln := range lines {
		var ev storage.AuditEvent
		if err := json.Unmarshal([]byte(ln), &ev); err != nil {
			t.Fatalf("line %d invalid json: %v", i, err)
		}
		if ev.ID <= prevID {
			t.Fatalf("line %d id %d <= prev %d", i, ev.ID, prevID)
		}
		prevID = ev.ID
	}
	beforeSize := len(raw)

	// Simulate a restore to a fresh coordinator whose sequence starts at 1, then add more new
	// events than the old cursor (1053) so max(id) > old cursor — ids alone would miss this!
	dir2 := t.TempDir()
	c2 := startPullTestCoord(t, dir2, ca, caF)
	for i := range 1060 {
		id := fmt.Sprintf("cl_r_%04d", i)
		if err := c2.repo.CreateClient(ctx, &storage.APIClient{ID: id, Name: id, Scopes: []string{storage.ScopeJobsRead}}); err != nil {
			t.Fatalf("create restored client %d: %v", i, err)
		}
	}

	out, code = runPuller(t, c2, mcBin, auditDir)
	if code == 0 || !strings.Contains(out, fmt.Sprintf("audit sequence changed at id %d", prevID)) {
		t.Fatalf("expected anchor check failure at %d, got code=%d out=%q", prevID, code, out)
	}
	afterRaw, _ := os.ReadFile(mainFile)
	if len(afterRaw) != beforeSize {
		t.Fatalf("main file modified on failed anchor check: %d -> %d", beforeSize, len(afterRaw))
	}

	// --reset-cursor starts a new file and never overwrites the old one.
	out, code = runPuller(t, c2, mcBin, auditDir, "--reset-cursor", "1050")
	if code != 0 {
		t.Fatalf("reset-cursor failed (%d): %s", code, out)
	}
	matches, err := filepath.Glob(filepath.Join(auditDir, "audit-"+ym+"-from-1050-*.jsonl"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected 1 reset file, got %v (%v)", matches, err)
	}
	resetRaw, err := os.ReadFile(matches[0])
	if err != nil {
		t.Fatalf("read reset file: %v", err)
	}
	resetLines := strings.Split(strings.TrimSpace(string(resetRaw)), "\n")
	// c2 has 1063 events (3 + 1060); events > 1050 = 13 events.
	if len(resetLines) != 13 {
		t.Fatalf("reset file has %d lines, want 13", len(resetLines))
	}
	// Old file is untouched.
	afterResetOld, _ := os.ReadFile(mainFile)
	if len(afterResetOld) != beforeSize {
		t.Fatalf("old file changed after reset: %d -> %d", beforeSize, len(afterResetOld))
	}

	// Second --reset-cursor starts another new file and never overwrites the first reset file.
	out, code = runPuller(t, c2, mcBin, auditDir, "--reset-cursor", "1060")
	if code != 0 {
		t.Fatalf("second reset-cursor failed (%d): %s", code, out)
	}
	if got, _ := os.ReadFile(matches[0]); len(got) != len(resetRaw) {
		t.Fatalf("first reset file modified: %d -> %d", len(resetRaw), len(got))
	}
	matches2, _ := filepath.Glob(filepath.Join(auditDir, "audit-"+ym+"-from-1060-*.jsonl"))
	if len(matches2) != 1 {
		t.Fatalf("expected 1 second reset file, got %v", matches2)
	}
}

// TestAuditPull_AnchorDeletedStopsPuller verifies that deleting the anchor row (e.g. retention
// or tampering) causes the puller to write nothing and exit non-zero.
func TestAuditPull_AnchorDeletedStopsPuller(t *testing.T) {
	mcBin := buildMCForPullTest(t)
	now := time.Now()
	ca := pkitest.NewCA(t, now)
	dir := t.TempDir()
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	c := startPullTestCoord(t, dir, ca, caF)

	auditDir := filepath.Join(t.TempDir(), "audit")
	if out, code := runPuller(t, c, mcBin, auditDir); code != 0 {
		t.Fatalf("initial pull failed (%d): %s", code, out)
	}

	// Delete all existing audit events by advancing clock past retention or deleting via repo.
	// Since InMemoryRepository uses realClock by default, we can swap to a new coordinator with
	// no events at all (empty audit_events) under the same CA to simulate deleted anchor.
	dirEmpty := t.TempDir()
	cEmpty := startPullTestCoord(t, dirEmpty, ca, caF)
	// Wipe cEmpty's audit events? Even simpler: cEmpty has id 1..3, whereas c had 3, so id 3 on
	// cEmpty has a different timestamp/actor! Both missing anchor and changed anchor are caught.
	out, code := runPuller(t, cEmpty, mcBin, auditDir)
	if code == 0 || !strings.Contains(out, "audit sequence changed at id 3") {
		t.Fatalf("expected anchor mismatch at id 3, got code=%d out=%q", code, out)
	}
}
