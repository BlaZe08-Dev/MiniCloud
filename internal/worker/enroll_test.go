package worker_test

import (
	"bytes"
	"context"
	"errors"
	"io"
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
	nodeDir := t.TempDir()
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
		{config.WorkerConfig{CoordinatorURL: srv.URL, CAFile: caF.Cert, NodeStateDir: t.TempDir()}, "worker enroll"},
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
			waitUntil(t, "renewal", func() bool { cs, _ := repo.ListNodeCredentials(ctx); return len(cs) == 2 })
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
