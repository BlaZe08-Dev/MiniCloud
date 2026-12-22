package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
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

	// True deleted-anchor case: coordinator returns an empty events list.
	now2 := time.Now()
	sc, sk := ca.Server(t, now2, "127.0.0.1")
	sf := pkitest.Write(t, t.TempDir(), "srv-empty", sc, sk)
	tlsCfg, err := pki.ServerTLSConfig(sf.Cert, sf.Key, caF.Cert, caF.Key, now2)
	if err != nil {
		t.Fatal(err)
	}
	emptySrv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"events":[]}`))
	}))
	emptySrv.TLS = tlsCfg
	emptySrv.Config.ErrorLog = log.New(io.Discard, "", 0)
	emptySrv.StartTLS()
	t.Cleanup(emptySrv.Close)

	cTrueEmpty := &pullTestCoord{url: emptySrv.URL, caFile: caF.Cert, tokenFile: c.tokenFile, rawToken: c.rawToken}
	out, code = runPuller(t, cTrueEmpty, mcBin, auditDir)
	if code == 0 || !strings.Contains(out, "audit sequence changed at id 3") {
		t.Fatalf("expected missing anchor failure at id 3, got code=%d out=%q", code, out)
	}
}

func startHangingTLSServer(t *testing.T, ca *pkitest.CA, caF pkitest.Files, onReq func()) (string, chan struct{}) {
	t.Helper()
	now := time.Now()
	sc, sk := ca.Server(t, now, "127.0.0.1")
	sf := pkitest.Write(t, t.TempDir(), "srv-hang", sc, sk)
	tlsCfg, err := pki.ServerTLSConfig(sf.Cert, sf.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if onReq != nil {
			onReq()
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	srv.TLS = tlsCfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL, release
}

// TestAuditPull_SilentCoordinatorTimesOut (V3-5i-fix1 F2): a coordinator that completes TLS and
// never answers must fail via mc's HTTP timeout rather than hanging indefinitely.
func TestAuditPull_SilentCoordinatorTimesOut(t *testing.T) {
	mcBin := buildMCForPullTest(t)
	ca := pkitest.NewCA(t, time.Now())
	caF := pkitest.Write(t, t.TempDir(), "ca", ca.CertPEM, ca.KeyPEM)
	rawTok, _, _ := storage.NewAPIToken()
	tokFile := filepath.Join(t.TempDir(), "audit.token")
	if err := os.WriteFile(tokFile, []byte(rawTok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	reqHit := make(chan struct{}, 1)
	hangURL, _ := startHangingTLSServer(t, ca, caF, func() {
		select {
		case reqHit <- struct{}{}:
		default:
		}
	})

	auditDir := filepath.Join(t.TempDir(), "audit")
	script := filepath.Join("..", "..", "scripts", "audit-pull.sh")
	cmd := exec.Command(script, "--dir", auditDir)
	cmd.Env = append(os.Environ(),
		"MINICLOUD_COORDINATOR_URL="+hangURL,
		"MINICLOUD_CA_FILE="+caF.Cert,
		"MINICLOUD_TOKEN_FILE="+tokFile,
		"MINICLOUD_TOKEN=",
		"MINICLOUD_MC_BIN="+mcBin,
		"MINICLOUD_HTTP_TIMEOUT=300ms",
	)
	start := time.Now()
	out, err := cmd.CombinedOutput()
	elapsed := time.Since(start)
	select {
	case <-reqHit:
	default:
		t.Fatalf("puller never reached coordinator (failed early?): %s", out)
	}
	if err == nil {
		t.Fatalf("expected non-zero exit on silent coordinator, got 0: %s", out)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("puller took too long to time out: %v", elapsed)
	}
}

// TestAuditPull_IsolatedPython (V3-5i-fix1 F3): running the puller from a directory containing a
// planted json.py must ignore it because python3 runs with -I.
func TestAuditPull_IsolatedPython(t *testing.T) {
	mcBin := buildMCForPullTest(t)
	ca := pkitest.NewCA(t, time.Now())
	caF := pkitest.Write(t, t.TempDir(), "ca", ca.CertPEM, ca.KeyPEM)
	c := startPullTestCoord(t, t.TempDir(), ca, caF)

	evilDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(evilDir, "json.py"), []byte("import sys\nprint('PLANTED json.py')\nsys.exit(42)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	auditDir := filepath.Join(t.TempDir(), "audit")
	script, err := filepath.Abs(filepath.Join("..", "..", "scripts", "audit-pull.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script, "--dir", auditDir)
	cmd.Dir = evilDir
	cmd.Env = append(os.Environ(),
		"MINICLOUD_COORDINATOR_URL="+c.url,
		"MINICLOUD_CA_FILE="+c.caFile,
		"MINICLOUD_TOKEN_FILE="+c.tokenFile,
		"MINICLOUD_TOKEN=",
		"MINICLOUD_MC_BIN="+mcBin,
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("puller failed in dir with planted json.py: %v\n%s", err, out)
	}
	if strings.Contains(string(out), "PLANTED") {
		t.Fatalf("planted json.py ran: %s", out)
	}
}

// TestAuditPull_OverlapLocked (V3-5i-fix1 F5): two concurrent runs against the same audit directory
// must not overlap; the second fails immediately on flock.
func TestAuditPull_OverlapLocked(t *testing.T) {
	mcBin := buildMCForPullTest(t)
	ca := pkitest.NewCA(t, time.Now())
	caF := pkitest.Write(t, t.TempDir(), "ca", ca.CertPEM, ca.KeyPEM)
	rawTok, _, _ := storage.NewAPIToken()
	tokFile := filepath.Join(t.TempDir(), "audit.token")
	if err := os.WriteFile(tokFile, []byte(rawTok+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	reqStarted := make(chan struct{}, 1)
	hangURL, release := startHangingTLSServer(t, ca, caF, func() {
		select {
		case reqStarted <- struct{}{}:
		default:
		}
	})
	auditDir := filepath.Join(t.TempDir(), "audit")
	script := filepath.Join("..", "..", "scripts", "audit-pull.sh")

	cmd1 := exec.Command(script, "--dir", auditDir)
	cmd1.Env = append(os.Environ(),
		"MINICLOUD_COORDINATOR_URL="+hangURL,
		"MINICLOUD_CA_FILE="+caF.Cert,
		"MINICLOUD_TOKEN_FILE="+tokFile,
		"MINICLOUD_TOKEN=",
		"MINICLOUD_MC_BIN="+mcBin,
		"MINICLOUD_HTTP_TIMEOUT=5s",
	)
	if err := cmd1.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reqStarted:
	case <-time.After(5 * time.Second):
		_ = cmd1.Process.Kill()
		t.Fatal("first puller did not reach coordinator in time")
	}

	cmd2 := exec.Command(script, "--dir", auditDir)
	cmd2.Env = append(os.Environ(),
		"MINICLOUD_COORDINATOR_URL="+hangURL,
		"MINICLOUD_CA_FILE="+caF.Cert,
		"MINICLOUD_TOKEN_FILE="+tokFile,
		"MINICLOUD_TOKEN=",
		"MINICLOUD_MC_BIN="+mcBin,
	)
	out2, err2 := cmd2.CombinedOutput()
	close(release)
	_ = cmd1.Wait()
	if err2 == nil {
		t.Fatalf("expected second overlapping run to fail, got exit 0: %s", out2)
	}
	if !strings.Contains(string(out2), "already in progress") {
		t.Fatalf("expected lock error message, got: %s", out2)
	}
}

// TestAuditPull_StateAtomic_NoSplitCrash (V3-5i-fix1 F5): cursor and anchor live in one state.json
// written atomically; an interrupted temp file leaves the prior state intact and the next pull
// succeeds without a false anchor mismatch.
func TestAuditPull_StateAtomic_NoSplitCrash(t *testing.T) {
	mcBin := buildMCForPullTest(t)
	ca := pkitest.NewCA(t, time.Now())
	caF := pkitest.Write(t, t.TempDir(), "ca", ca.CertPEM, ca.KeyPEM)
	c := startPullTestCoord(t, t.TempDir(), ca, caF)

	auditDir := filepath.Join(t.TempDir(), "audit")
	if out, code := runPuller(t, c, mcBin, auditDir); code != 0 {
		t.Fatalf("initial pull failed (%d): %s", code, out)
	}

	stateBytes, err := os.ReadFile(filepath.Join(auditDir, "state.json"))
	if err != nil {
		t.Fatalf("expected single state.json: %v", err)
	}
	var st struct {
		Cursor int64          `json:"cursor"`
		Anchor map[string]any `json:"anchor"`
	}
	if err := json.Unmarshal(stateBytes, &st); err != nil || st.Cursor != 3 || st.Anchor == nil {
		t.Fatalf("unexpected state.json %q: %v", stateBytes, err)
	}
	// Simulate an interrupted write before rename: leftover tmp file with mismatched cursor/anchor.
	if err := os.WriteFile(filepath.Join(auditDir, "state.json.tmp.99999"), []byte(`{"cursor":999,"anchor":null}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, code := runPuller(t, c, mcBin, auditDir); code != 0 {
		t.Fatalf("pull after leftover tmp failed (%d): %s", code, out)
	}
}
