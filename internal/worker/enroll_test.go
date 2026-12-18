package worker_test

import (
	"bytes"
	"context"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io"
	"io/fs"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker/workertest"
)

// authCoordinator is the real api.Server with auth on and enrollment on, behind the production
// listener tls.Config, in memory. It returns the server, its repository and the CA file.
func authCoordinator(t *testing.T) (*httptest.Server, *storage.InMemoryRepository, string, *pki.Issuer) {
	t.Helper()
	now, dir := time.Now(), t.TempDir()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	sc, sk := ca.Server(t, now, "127.0.0.1")
	sf := pkitest.Write(t, dir, "server", sc, sk)
	tlsCfg, err := pki.ServerTLSConfig(sf.Cert, sf.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	iss, err := pki.LoadIssuer(caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	srv := httptest.NewUnstartedServer(api.NewServer("0.0.0.0:8080", svc, api.WithAuth(repo), api.WithNodeIssuer(iss)).Handler())
	srv.TLS = tlsCfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	if err := repo.CreateClient(context.Background(), &storage.APIClient{ID: "cl_admin", Name: "admin", Scopes: []string{storage.ScopeAdmin}}); err != nil {
		t.Fatal(err)
	}
	return srv, repo, caF.Cert, iss
}

func newEnrollToken(t *testing.T, repo *storage.InMemoryRepository, node *string) string {
	t.Helper()
	raw, hash, _ := storage.NewEnrollToken()
	if err := repo.CreateEnrollToken(context.Background(), &storage.EnrollmentToken{ID: "et_" + raw[4:12], Hash: hash, NodeID: node, CreatedBy: "cl_admin"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	return raw
}

// logCapture sends slog to a buffer for the test.
func logCapture(t *testing.T) func() string {
	var buf bytes.Buffer
	var mu sync.Mutex
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(writerFunc(func(p []byte) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		return buf.Write(p)
	}), nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return func() string { mu.Lock(); defer mu.Unlock(); return buf.String() }
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestWorker_EnrollPendingThenApproved (ADR-0025 Section 6.2 steps 3 to 9, Section 11 "worker while
// pending"): Enroll writes the key 0600 and the certificate, and the fingerprint is the stored one; a
// second Enroll without force is refused before sending anything. The agent then waits: it logs the
// fingerprint line exactly once and never registers. After approval it registers its worker bound to
// the certificate's node. A second run of the approved node starts at once (control: no pending line).
func TestWorker_EnrollPendingThenApproved(t *testing.T) {
	defer worker.SetPendingStatusBaseForTest(20 * time.Millisecond)()
	srv, repo, caFile, _ := authCoordinator(t)
	dir := filepath.Join(t.TempDir(), "state") // created 0700 by LoadOrCreateNodeID
	cfg := &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: srv.URL, CAFile: caFile, TotalSlots: 1,
		HeartbeatInterval: time.Second, NodeStateDir: dir}
	ctx := context.Background()

	nodeID, fp, err := worker.Enroll(ctx, cfg, newEnrollToken(t, repo, nil), "desk", false)
	if err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(filepath.Join(dir, "node.key")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("node key: %v %v", fi, err)
	}
	creds, _ := repo.ListNodeCredentials(ctx)
	if len(creds) != 1 || creds[0].Fingerprint.String() != fp || creds[0].NodeID != nodeID || creds[0].DisplayName != "desk" {
		t.Fatalf("stored credential %+v, enrolled %s %s", creds, nodeID, fp)
	}
	if _, _, err := worker.Enroll(ctx, cfg, newEnrollToken(t, repo, nil), "desk", false); err == nil || !strings.Contains(err.Error(), "exists") {
		t.Fatalf("second enroll without force: %v", err)
	}

	logs := logCapture(t)
	pendingLine := "node pending approval; certificate fingerprint " + fp
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(runCtx) }()
	waitUntil(t, "the pending line", func() bool { return strings.Contains(logs(), pendingLine) })
	time.Sleep(300 * time.Millisecond) // several status rounds
	if ws, _ := repo.ListWorkers(ctx); len(ws) != 0 {
		t.Fatalf("pending worker registered %d workers", len(ws))
	}
	if _, err := repo.ApproveNodeCredential(ctx, nodeID, creds[0].Fingerprint, "cl_admin"); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "registration after approval", func() bool { w, err := repo.GetWorker(ctx, "w1"); return err == nil && w.NodeID != nil })
	if w, _ := repo.GetWorker(ctx, "w1"); *w.NodeID != nodeID {
		t.Fatalf("worker bound to %s, want %s", *w.NodeID, nodeID)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run after cancel: %v", err)
	}
	if n := strings.Count(logs(), "node pending approval"); n != 1 {
		t.Fatalf("pending line logged %d times, want exactly once", n)
	}

	// Control: an approved node starts at once, with no pending line.
	before := strings.Count(logs(), "worker successfully registered")
	runCtx, cancel = context.WithCancel(ctx)
	defer cancel()
	go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(runCtx) }()
	waitUntil(t, "second registration", func() bool { return strings.Count(logs(), "worker successfully registered") > before })
	if n := strings.Count(logs(), "node pending approval"); n != 1 {
		t.Fatalf("approved node logged the pending line again (%d)", n)
	}
	cancel()
	<-done
}

// TestWorker_RejectedStops (Section 6.2 steps 8 and 9): revoking a pending node stops the waiting
// worker with ErrNodeRejected, which tells the owner to enroll again; it never registered.
func TestWorker_RejectedStops(t *testing.T) {
	defer worker.SetPendingStatusBaseForTest(20 * time.Millisecond)()
	srv, repo, caFile, _ := authCoordinator(t)
	cfg := &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: srv.URL, CAFile: caFile, TotalSlots: 1,
		HeartbeatInterval: time.Second, NodeStateDir: filepath.Join(t.TempDir(), "state")}
	ctx := context.Background()
	nodeID, _, err := worker.Enroll(ctx, cfg, newEnrollToken(t, repo, nil), "", false)
	if err != nil {
		t.Fatal(err)
	}
	logs := logCapture(t)
	done := make(chan error, 1)
	go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx) }()
	waitUntil(t, "the pending line", func() bool { return strings.Contains(logs(), "node pending approval") })
	if _, err := repo.RevokeNode(ctx, nodeID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if !errors.Is(err, worker.ErrNodeRejected) || !strings.Contains(err.Error(), "worker enroll") {
			t.Fatalf("Run = %v, want ErrNodeRejected", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the rejected worker did not stop")
	}
	if ws, _ := repo.ListWorkers(ctx); len(ws) != 0 {
		t.Fatalf("rejected worker registered %d workers", len(ws))
	}
}

// TestWorker_TLSTransport moves the V3-2a cmd/worker transport test into the agent (the process-wide
// http.DefaultTransport swap is gone): https needs MINICLOUD_CA_FILE, a CA file needs https, https
// needs an enrolled node certificate, and http without a CA keeps today's client and leaves
// http.DefaultTransport untouched. A 307 answer is not followed (the target sees nothing; control:
// the coordinator saw the agent's status calls over mTLS).
func TestWorker_TLSTransport(t *testing.T) {
	now, dir := time.Now(), t.TempDir()
	ca := pkitest.NewCA(t, now)
	caF := pkitest.Write(t, dir, "ca", ca.CertPEM, ca.KeyPEM)
	sc, sk := ca.Server(t, now, "127.0.0.1")
	sf := pkitest.Write(t, dir, "server", sc, sk)
	tlsCfg, err := pki.ServerTLSConfig(sf.Cert, sf.Key, caF.Cert, caF.Key, now)
	if err != nil {
		t.Fatal(err)
	}
	var targetHits, seen atomic.Int64
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { targetHits.Add(1) }))
	defer target.Close()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS != nil && len(r.TLS.VerifiedChains) > 0 {
			seen.Add(1)
		}
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	srv.TLS = tlsCfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	defer srv.Close()

	// A node certificate from the CA, as enrollment writes it.
	iss, _ := pki.NewIssuer(ca.CertPEM, ca.KeyPEM, now)
	nodeDir := filepath.Join(t.TempDir(), "node")
	if err := os.Mkdir(nodeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	key, csr, _ := pki.NewNodeKey("11111111-1111-4111-8111-111111111111")
	nc, err := iss.IssueNode(csr, "11111111-1111-4111-8111-111111111111", now)
	if err != nil {
		t.Fatal(err)
	}
	pkitest.Write(t, nodeDir, "node", nc.PEM, key)

	run := func(cfg *config.WorkerConfig) error {
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		cfg.WorkerID, cfg.TotalSlots, cfg.HeartbeatInterval = "w-tls", 1, time.Second
		return worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx)
	}
	if err := run(&config.WorkerConfig{CoordinatorURL: srv.URL, CAFile: caF.Cert, NodeStateDir: nodeDir}); err != nil {
		t.Fatalf("redirect run: %v", err)
	}
	if seen.Load() == 0 {
		t.Fatal("control: the coordinator never saw an mTLS request")
	}
	if targetHits.Load() != 0 {
		t.Fatalf("redirect target received %d requests", targetHits.Load())
	}
	orig := http.DefaultTransport
	for _, tc := range []struct {
		cfg  config.WorkerConfig
		want string
	}{
		{config.WorkerConfig{CoordinatorURL: srv.URL, NodeStateDir: nodeDir}, "MINICLOUD_CA_FILE"},
		{config.WorkerConfig{CoordinatorURL: "http://127.0.0.1:1", CAFile: caF.Cert}, "not https"},
		{config.WorkerConfig{CoordinatorURL: srv.URL, CAFile: caF.Cert, NodeStateDir: filepath.Join(t.TempDir(), "unenrolled")}, "worker enroll"},
	} {
		if err := run(&tc.cfg); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%+v: err = %v, want %q", tc.cfg, err, tc.want)
		}
	}
	if http.DefaultTransport != orig {
		t.Fatal("the agent changed http.DefaultTransport")
	}
}

// TestWorker_RenewsAtTwoThirds (ADR-0025 Section 4.5): an approved node whose certificate has passed
// two thirds of its lifetime (issued 61 of 90 days ago) renews when the agent starts: a second
// credential, approved without a second approval, new key and certificate on disk (key 0600), and the
// agent keeps working with it (registers). Control: a fresh certificate (issued now) is not renewed.
func TestWorker_RenewsAtTwoThirds(t *testing.T) {
	for _, tc := range []struct {
		age   time.Duration
		renew bool
	}{{0, false}, {61 * 24 * time.Hour, true}} {
		srv, repo, caFile, iss := authCoordinator(t)
		ctx := context.Background()
		dir := filepath.Join(t.TempDir(), "state")
		cfg := &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: srv.URL, CAFile: caFile, TotalSlots: 1,
			HeartbeatInterval: time.Second, NodeStateDir: dir}
		nodeID, err := platform.LoadOrCreateNodeID(dir)
		if err != nil {
			t.Fatal(err)
		}
		key, csr, _ := pki.NewNodeKey(nodeID)
		nc, err := iss.IssueNode(csr, nodeID, time.Now().Add(-tc.age))
		if err != nil {
			t.Fatal(err)
		}
		cred := &storage.NodeCredential{Serial: nc.Serial, NodeID: nodeID, Fingerprint: nc.Fingerprint, NotBefore: nc.NotBefore, NotAfter: nc.NotAfter}
		_, hash, _ := storage.NewEnrollToken()
		if err := repo.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: "et_r", Hash: hash, CreatedBy: "cl_admin"}, time.Hour); err != nil {
			t.Fatal(err)
		}
		if err := repo.Enroll(ctx, hash, "", cred); err != nil {
			t.Fatal(err)
		}
		if _, err := repo.ApproveNodeCredential(ctx, nodeID, cred.Fingerprint, "cl_admin"); err != nil {
			t.Fatal(err)
		}
		pkitest.Write(t, dir, "node", nc.PEM, key)
		if err := os.Chmod(filepath.Join(dir, "node.key"), 0o600); err != nil {
			t.Fatal(err)
		}

		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(runCtx) }()
		waitUntil(t, "registration", func() bool { _, err := repo.GetWorker(ctx, "w1"); return err == nil })
		if tc.renew {
			// FLAKY-6: wait for the worker's side (renewed pair installed on disk), not only the coordinator's
			// second credential; cancelling in between aborts or outruns the write (Run does not wait for it).
			waitUntil(t, "renewal on disk", func() bool {
				p, err := pki.LoadNodeCert(filepath.Join(dir, "node.crt"), filepath.Join(dir, "node.key"))
				return err == nil && pki.CertSerial(p.Leaf) != nc.Serial
			})
		} else {
			time.Sleep(300 * time.Millisecond)
		}
		cancel()
		<-done
		creds, _ := repo.ListNodeCredentials(ctx)
		if want := map[bool]int{false: 1, true: 2}[tc.renew]; len(creds) != want {
			t.Fatalf("age %v: %d credentials, want %d", tc.age, len(creds), want)
		}
		for _, c := range creds {
			if c.State != storage.NodeStateApproved {
				t.Fatalf("age %v: credential %s is %s", tc.age, c.Serial, c.State)
			}
		}
		disk, err := pki.LoadNodeCert(filepath.Join(dir, "node.crt"), filepath.Join(dir, "node.key"))
		if err != nil {
			t.Fatal(err)
		}
		if renewed := pki.CertSerial(disk.Leaf) != nc.Serial; renewed != tc.renew {
			t.Fatalf("age %v: certificate on disk renewed=%v, want %v", tc.age, renewed, tc.renew)
		}
	}
}

// TestWorker_RunWaitsForRenewal (F-FLAKY-6-1): Run does not return while a certificate renewal is
// writing the node key and certificate; once it returns, the renewed pair is fully installed and no
// renewal step runs any more. The renewal is held after its first write while ctx is cancelled, which
// reaches Run either in registration (early return) or in the poll loop.
func TestWorker_RunWaitsForRenewal(t *testing.T) {
	srv, repo, caFile, iss := authCoordinator(t)
	cfg, nc := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 61*24*time.Hour)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	var returned, lateSteps atomic.Bool
	defer worker.SetRenewStepForTest(func(s string) error {
		if returned.Load() {
			lateSteps.Store(true)
		}
		if s == "key-written" {
			once.Do(func() { close(entered); <-release })
		}
		return nil
	})()

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx) }()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("renewal never started writing")
	}
	cancel()
	select {
	case err := <-done:
		returned.Store(true)
		close(release)
		t.Fatalf("Run returned (%v) while the renewal was writing the node key and certificate", err)
	case <-time.After(300 * time.Millisecond): // Run must still be waiting; it cannot return before release
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
	returned.Store(true)

	dir := cfg.NodeStateDir
	disk, err := pki.LoadNodeCert(filepath.Join(dir, "node.crt"), filepath.Join(dir, "node.key"))
	if err != nil {
		t.Fatal(err)
	}
	if pki.CertSerial(disk.Leaf) == nc.Serial {
		t.Fatal("certificate on disk not renewed when Run returned")
	}
	for _, p := range []string{"node.crt.new", "node.key.new"} {
		if _, err := os.Stat(filepath.Join(dir, p)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s left after Run returned: %v", p, err)
		}
	}
	time.Sleep(100 * time.Millisecond) // negative check: nothing renews after Run returned
	if lateSteps.Load() {
		t.Fatal("a renewal step ran after Run returned")
	}
}

// renewLoopRig runs only the renewal loop of an approved node whose certificate was issued age ago.
// Timers (clk) and the wall clock (ahead, added to the start time) move separately, as across a suspend.
type renewLoopRig struct {
	srv   *httptest.Server
	repo  *storage.InMemoryRepository
	clk   *workertest.FakeClock
	ahead atomic.Int64 // time.Duration
}

func startRenewLoop(t *testing.T, age, ahead time.Duration) *renewLoopRig {
	t.Helper()
	srv, repo, caFile, iss := authCoordinator(t)
	cfg, _ := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, age)
	start := time.Now()
	r := &renewLoopRig{srv: srv, repo: repo, clk: workertest.NewFakeClock(start)}
	r.ahead.Store(int64(ahead))
	a := worker.NewAgent(cfg, executor.NewRegistry())
	a.SetClock(r.clk)
	worker.SetNowForTest(a, func() time.Time { return start.Add(time.Duration(r.ahead.Load())) })
	if err := worker.SetupTLSForTest(a); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); worker.CertRenewLoopForTest(ctx, a) }()
	t.Cleanup(func() { cancel(); <-done })
	return r
}

// wantCreds waits for the loop's n-th wait, then checks the number of credentials the coordinator issued.
func (r *renewLoopRig) wantCreds(t *testing.T, wait, creds int) {
	t.Helper()
	waitUntil(t, "the loop's next wait", func() bool { return len(r.clk.Requested()) >= wait })
	if cs, err := r.repo.ListNodeCredentials(context.Background()); err != nil || len(cs) != creds {
		t.Fatalf("at wait %d: %d credentials (err %v), want %d", wait, len(cs), err, creds)
	}
}

// TestWorker_CertRenew_ClockJump (ADR-0027 G1): the wall clock jumps past the renewal point while the
// loop's timer does not advance, as across a suspend; the loop renews within one more hour of timer time.
// Control: an hour with no jump renews nothing.
func TestWorker_CertRenew_ClockJump(t *testing.T) {
	r := startRenewLoop(t, 0, 0)
	r.wantCreds(t, 1, 1)
	r.ahead.Store(int64(time.Hour))
	r.clk.Advance(time.Hour)
	r.wantCreds(t, 2, 1)

	r.ahead.Store(int64(61 * 24 * time.Hour))
	r.clk.Advance(time.Hour)
	r.wantCreds(t, 3, 2)
}

// TestWorker_CertRenew_NoHotLoop (ADR-0027 G2): on a worker 70 days ahead every fresh certificate already
// looks due. It renews once, then not again for an hour. Control: after that hour it does renew.
func TestWorker_CertRenew_NoHotLoop(t *testing.T) {
	r := startRenewLoop(t, 0, 70*24*time.Hour)
	r.wantCreds(t, 1, 2)
	r.clk.Advance(time.Hour - time.Second)
	if r.clk.Pending() != 1 {
		t.Fatal("the wait after a successful renewal ended before one hour")
	}
	r.wantCreds(t, 1, 2)
	r.clk.Advance(time.Second)
	r.wantCreds(t, 2, 3)
}

const expiredLine = "node certificate has expired"

// TestWorker_CertRenew_Expired (ADR-0027 G1): when the certificate has expired, each failed renewal logs
// an error that tells the owner to enroll again, and the loop keeps retrying. Control: a renewal that
// fails with an unexpired certificate logs no such line.
func TestWorker_CertRenew_Expired(t *testing.T) {
	for _, tc := range []struct {
		age     time.Duration
		expired bool
	}{{61 * 24 * time.Hour, false}, {91 * 24 * time.Hour, true}} {
		logs := logCapture(t)
		r := startRenewLoop(t, tc.age, 0)
		if !tc.expired {
			waitUntil(t, "the first renewal", func() bool { return len(r.clk.Requested()) == 1 })
			r.srv.Close()
			r.ahead.Store(int64(61 * 24 * time.Hour)) // the renewed certificate is due, not expired
			r.clk.Advance(time.Hour)
		}
		waitUntil(t, "a failed renewal", func() bool { return strings.Contains(logs(), "renewal failed") && r.clk.Pending() == 1 })
		before := len(r.clk.Requested())
		r.clk.Advance(time.Minute)
		waitUntil(t, "a retry", func() bool { return len(r.clk.Requested()) > before })
		out := logs()
		if failed, n := strings.Count(out, "renewal failed"), strings.Count(out, expiredLine); failed != 2 || n != map[bool]int{true: 2}[tc.expired] {
			t.Fatalf("expired=%v: %d failures, %d expired lines:\n%s", tc.expired, failed, n, out)
		}
		if tc.expired && !strings.Contains(out, "worker enroll --force --token-file") {
			t.Fatalf("the expired line does not say how to enroll again:\n%s", out)
		}
	}
}

// TestWorker_StartWithExpiredCert (ADR-0027 G1): a worker started with an expired certificate never gets
// past the approval check, so that loop logs the same line; the worker does not register and stops cleanly.
func TestWorker_StartWithExpiredCert(t *testing.T) {
	defer worker.SetPendingStatusBaseForTest(20 * time.Millisecond)()
	srv, repo, caFile, iss := authCoordinator(t)
	cfg, _ := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 91*24*time.Hour)
	logs := logCapture(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx) }()
	waitUntil(t, "two expired lines", func() bool { return strings.Count(logs(), expiredLine) >= 2 })
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run after cancel: %v", err)
	}
	if ws, _ := repo.ListWorkers(context.Background()); len(ws) != 0 {
		t.Fatalf("%d workers registered with an expired certificate", len(ws))
	}
}

// approvedNodeOnDisk enrolls and approves a node in repo whose certificate was issued age ago, and
// writes its key and certificate into a fresh node state directory. It returns the worker config and
// the issued certificate.
func approvedNodeOnDisk(t *testing.T, srvURL, caFile string, repo *storage.InMemoryRepository, iss *pki.Issuer, age time.Duration) (*config.WorkerConfig, *pki.NodeCert) {
	t.Helper()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "state")
	nodeID, err := platform.LoadOrCreateNodeID(dir)
	if err != nil {
		t.Fatal(err)
	}
	key, csr, _ := pki.NewNodeKey(nodeID)
	nc, err := iss.IssueNode(csr, nodeID, time.Now().Add(-age))
	if err != nil {
		t.Fatal(err)
	}
	cred := &storage.NodeCredential{Serial: nc.Serial, NodeID: nodeID, Fingerprint: nc.Fingerprint, NotBefore: nc.NotBefore, NotAfter: nc.NotAfter}
	if now := time.Now(); cred.NotAfter.Before(now) {
		cred.NotAfter = now.Add(time.Hour) // the store approves only unexpired credentials; the certificate itself stays expired
	}
	_, hash, _ := storage.NewEnrollToken()
	if err := repo.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: "et_" + nc.Serial[:8], Hash: hash, CreatedBy: "cl_admin"}, time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := repo.Enroll(ctx, hash, "", cred); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.ApproveNodeCredential(ctx, nodeID, cred.Fingerprint, "cl_admin"); err != nil {
		t.Fatal(err)
	}
	pkitest.Write(t, dir, "node", nc.PEM, key)
	if err := os.Chmod(filepath.Join(dir, "node.key"), 0o600); err != nil {
		t.Fatal(err)
	}
	return &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: srvURL, CAFile: caFile, TotalSlots: 1,
		HeartbeatInterval: time.Second, NodeStateDir: dir}, nc
}

// TestWorker_RenewalCrashAtEachStep (F-V3-2c-audit-1): a renewal stopped after each of its four
// steps (new key written, new certificate written, key installed, certificate installed) never
// leaves the worker without a usable pair. A new agent's TLS setup loads a matching pair (the old
// one if only the new key was written, else the new one), the installed files are that pair, no
// pending file is left, and the loaded credential is approved on the coordinator; this holds also
// when the first recovery attempt itself stops after installing the key. Control: a renewal
// with no crash installs the new pair.
func TestWorker_RenewalCrashAtEachStep(t *testing.T) {
	srv, repo, caFile, iss := authCoordinator(t)
	ctx := context.Background()
	for _, tc := range []struct {
		step   string
		newOne bool
	}{{"key-written", false}, {"cert-written", true}, {"key-installed", true}, {"cert-installed", true}, {"", true}} {
		cfg, old := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 0)
		a := worker.NewAgent(cfg, executor.NewRegistry())
		if err := worker.SetupTLSForTest(a); err != nil {
			t.Fatal(err)
		}
		crash := errors.New("crash")
		restore := worker.SetRenewStepForTest(func(s string) error {
			if s == tc.step {
				return crash
			}
			return nil
		})
		err := worker.RenewNodeCertForTest(ctx, a)
		restore()
		if (tc.step != "") != errors.Is(err, crash) {
			t.Fatalf("step %q: renew = %v", tc.step, err)
		}

		// A recovery that itself stops after installing the key must leave a recoverable state too.
		restore = worker.SetRenewStepForTest(func(s string) error {
			if s == "key-installed" {
				return crash
			}
			return nil
		})
		_ = worker.SetupTLSForTest(worker.NewAgent(cfg, executor.NewRegistry()))
		restore()

		b := worker.NewAgent(cfg, executor.NewRegistry())
		if err := worker.SetupTLSForTest(b); err != nil {
			t.Fatalf("step %q: the restarted worker has no usable pair: %v", tc.step, err)
		}
		serial := worker.NodeCertSerialForTest(b)
		if (serial != old.Serial) != tc.newOne {
			t.Fatalf("step %q: loaded serial %s (old %s), want new=%v", tc.step, serial, old.Serial, tc.newOne)
		}
		disk, err := pki.LoadNodeCert(filepath.Join(cfg.NodeStateDir, "node.crt"), filepath.Join(cfg.NodeStateDir, "node.key"))
		if err != nil || pki.CertSerial(disk.Leaf) != serial {
			t.Fatalf("step %q: installed pair %v, err %v; want serial %s", tc.step, disk, err, serial)
		}
		for _, f := range []string{"node.crt.new", "node.key.new"} {
			if _, err := os.Stat(filepath.Join(cfg.NodeStateDir, f)); err == nil {
				t.Fatalf("step %q: %s left behind", tc.step, f)
			}
		}
		if c, err := repo.AuthenticateNodeCert(ctx, serial, pki.CertFingerprint(disk.Leaf)); err != nil || c.State != storage.NodeStateApproved {
			t.Fatalf("step %q: loaded credential %+v %v, want approved", tc.step, c, err)
		}
	}
}

// TestWorker_RenewSaveFailureNoNewCredential (F-V3-4a-1): when the coordinator signs a renewal but
// the worker cannot save the pair, the retries save that same pair and do not ask for another, so
// node_credentials gains exactly one row however often the save fails. Once the save works the new
// pair is used and installed. Control: the first renewal adds one row.
func TestWorker_RenewSaveFailureNoNewCredential(t *testing.T) {
	srv, repo, caFile, iss := authCoordinator(t)
	ctx := context.Background()
	cfg, old := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 0)
	a := worker.NewAgent(cfg, executor.NewRegistry())
	if err := worker.SetupTLSForTest(a); err != nil {
		t.Fatal(err)
	}
	rows := func() int { c, _ := repo.ListNodeCredentials(ctx); return len(c) }
	before := rows()
	full := errors.New("disk full")
	restore := worker.SetRenewStepForTest(func(string) error { return full })
	for i := range 4 {
		if err := worker.RenewNodeCertForTest(ctx, a); !errors.Is(err, full) {
			t.Fatalf("try %d: renew = %v, want the save error", i, err)
		}
		if got := rows(); got != before+1 {
			t.Fatalf("try %d: %d credential rows, want %d (one signed renewal, not one per retry)", i, got, before+1)
		}
		if worker.NodeCertSerialForTest(a) != old.Serial {
			t.Fatalf("try %d: an unsaved pair is in use", i)
		}
	}
	restore()
	if err := worker.RenewNodeCertForTest(ctx, a); err != nil {
		t.Fatal(err)
	}
	serial := worker.NodeCertSerialForTest(a)
	if serial == old.Serial || rows() != before+1 {
		t.Fatalf("after the save works: serial %s (old %s), %d rows; want the signed pair and %d rows", serial, old.Serial, rows(), before+1)
	}
	disk, err := pki.LoadNodeCert(filepath.Join(cfg.NodeStateDir, "node.crt"), filepath.Join(cfg.NodeStateDir, "node.key"))
	if err != nil || pki.CertSerial(disk.Leaf) != serial {
		t.Fatalf("installed pair %v, err %v; want serial %s", disk, err, serial)
	}
}

// TestWorker_RevokedStops (orchestrator decision, V3-2c fix round 1): an approved, registered worker
// whose node is revoked stops on its next call (heartbeat or poll, now 401) and Run returns
// ErrNodeRejected, whose message tells the owner to enroll again; it does not retry. Control: the
// same worker, not revoked, is still running after the same wait and returns nil when cancelled.
func TestWorker_RevokedStops(t *testing.T) {
	for _, revoke := range []bool{false, true} {
		srv, repo, caFile, iss := authCoordinator(t)
		ctx := context.Background()
		cfg, nc := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 0)
		logs := logCapture(t)
		runCtx, cancel := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(runCtx) }()
		waitUntil(t, "registration", func() bool { _, err := repo.GetWorker(ctx, "w1"); return err == nil })
		if revoke {
			nodeID, _ := pki.NodeIDFromCert(mustParse(t, nc.PEM))
			if _, err := repo.RevokeNode(ctx, nodeID); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case err := <-done:
			if !revoke {
				t.Fatalf("control: the worker stopped on its own: %v", err)
			}
			if !errors.Is(err, worker.ErrNodeRejected) || !strings.Contains(err.Error(), "worker enroll") {
				t.Fatalf("Run = %v, want ErrNodeRejected", err)
			}
			if !strings.Contains(logs(), "worker stopping") {
				t.Fatalf("no stop message in the log:\n%s", logs())
			}
		case <-time.After(5 * time.Second):
			if revoke {
				t.Fatal("the revoked worker did not stop")
			}
		}
		cancel()
		if !revoke {
			if err := <-done; err != nil {
				t.Fatalf("control: Run after cancel = %v", err)
			}
		}
	}
}

func mustParse(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()
	b, _ := pem.Decode(certPEM)
	c, err := x509.ParseCertificate(b.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
