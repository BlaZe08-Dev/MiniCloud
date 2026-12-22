package worker_test

// Audit tests for V3-5j (worker distrust, ADR-0028 Section 21).

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// TestAuditDistrust_WriteFailureLeavesIdentityAndMarker reproduces F-V3-5j-audit-1 (item 1):
// when step 1 (writing distrusted-cas) or step 2 (writing DISTRUSTED) fails—as on a full disk—
// Distrust returns immediately without attempting an empty marker and without deleting node.key or
// node.crt, leaving the worker's identity intact.
func TestAuditDistrust_WriteFailureLeavesIdentityAndMarker(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	caFile := dtWrite(t, t.TempDir(), "ca.crt", caPEM)

	t.Run("list-write-fails", func(t *testing.T) {
		dir := dtIdentity(t)
		// Making distrusted-cas a directory forces appendSync to fail (EISDIR) even under any uid.
		if err := os.Mkdir(filepath.Join(dir, worker.DistrustedCAsFile), 0o700); err != nil {
			t.Fatal(err)
		}
		var out bytes.Buffer
		err := worker.Distrust(dir, caFile, "disk full", nil, dtNow, &out)
		if err == nil {
			t.Fatal("Distrust succeeded despite unwritable distrusted-cas")
		}
		if _, lerr := os.Lstat(filepath.Join(dir, worker.DistrustMarkerFile)); lerr == nil {
			t.Fatal("unexpected DISTRUSTED marker written")
		}
		if _, kerr := os.Lstat(filepath.Join(dir, "node.key")); kerr != nil {
			t.Fatalf("node.key was deleted (%v); expected reproduction of F-V3-5j-audit-1 where it survives", kerr)
		}
	})

	t.Run("marker-write-fails", func(t *testing.T) {
		dir := dtIdentity(t)
		// Pre-creating DISTRUSTED as a non-empty directory makes exists(marker) true, so test via
		// distrustStep("list-written") failing before step 2.
		restore := worker.SetDistrustStepForTest(func(step string) error {
			if step == "list-written" {
				return errors.New("simulated ENOSPC")
			}
			return nil
		})
		defer restore()

		var out bytes.Buffer
		err := worker.Distrust(dir, caFile, "disk full", nil, dtNow, &out)
		if err == nil {
			t.Fatal("Distrust succeeded despite step failure")
		}
		if _, kerr := os.Lstat(filepath.Join(dir, "node.key")); kerr != nil {
			t.Fatalf("node.key was deleted (%v); expected reproduction of F-V3-5j-audit-1 where it survives", kerr)
		}
	})
}

// TestAuditDistrust_FullSlotPoolExits78 (item 5): when TotalSlots is full and the poll loop is
// blocked in acquireSlot, writing DISTRUSTED still unwinds Run with ErrDistrusted (exit 78)
// within 2 s and stops the running attempt.
func TestAuditDistrust_FullSlotPoolExits78(t *testing.T) {
	c := &dtCoord{}
	ts := httptest.NewServer(c)
	t.Cleanup(ts.Close)
	dir := t.TempDir()
	stopper := &dtStopper{started: make(chan struct{}), stopFor: 50 * time.Millisecond}
	reg := executor.NewRegistry()
	reg.Register(stopper)
	c.queue = []*coordinator.WorkAssignment{{
		JobID: "job_full", AttemptID: "att_full", LeaseToken: "tok", TaskType: "stopper",
		Payload: json.RawMessage(`{}`), TimeoutSeconds: 60, LeaseDurationSeconds: 10,
	}}
	cfg := &config.WorkerConfig{
		WorkerID: "w1", CoordinatorURL: ts.URL, TotalSlots: 1,
		HeartbeatInterval: time.Hour, NodeStateDir: dir,
	}
	a := worker.NewAgent(cfg, reg)
	slotBlocked := make(chan struct{})
	var once sync.Once
	worker.SetSlotWaitHook(a, func() { once.Do(func() { close(slotBlocked) }) })

	done := make(chan error, 1)
	go func() { done <- a.Run(context.Background()) }()

	select {
	case <-stopper.started:
	case <-time.After(5 * time.Second):
		t.Fatal("attempt did not start")
	}
	select {
	case <-slotBlocked:
	case <-time.After(5 * time.Second):
		t.Fatal("poll loop did not block in acquireSlot")
	}

	dtWrite(t, dir, worker.DistrustMarkerFile, []byte("ab 2026-12-22T10:00:00Z full-pool\n"))
	start := time.Now()
	select {
	case err := <-done:
		if !errors.Is(err, worker.ErrDistrusted) {
			t.Fatalf("Run = %v, want ErrDistrusted", err)
		}
		if time.Since(start) > 2*time.Second {
			t.Fatalf("Run took %v after marker, want <= 2s", time.Since(start))
		}
		if !stopper.stopped.Load() {
			t.Fatal("running attempt was not stopped before Run returned")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after marker while slot pool was full")
	}
}

// TestAuditDistrust_FailOpenSpotsOnHTTPS (item 4): when caFile is unreadable or nodeStateDir fails
// (HOME and MINICLOUD_NODE_STATE_DIR unset), an https worker still fails closed before any request.
func TestAuditDistrust_FailOpenSpotsOnHTTPS(t *testing.T) {
	t.Run("unreadable-ca-file", func(t *testing.T) {
		var hits atomic.Int64
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
		t.Cleanup(srv.Close)

		dir := t.TempDir()
		dtWrite(t, dir, worker.DistrustedCAsFile, []byte("ab 2026-12-22T10:00:00Z old\n"))
		cfg := &config.WorkerConfig{
			WorkerID: "w1", CoordinatorURL: srv.URL,
			CAFile:       filepath.Join(dir, "missing-ca.crt"),
			NodeStateDir: dir, TotalSlots: 1, HeartbeatInterval: time.Second,
		}
		err := worker.NewAgent(cfg, executor.NewRegistry()).Run(context.Background())
		if err == nil {
			t.Fatal("Run succeeded with missing CA file")
		}
		if hits.Load() != 0 {
			t.Fatalf("%d requests reached server", hits.Load())
		}
	})

	t.Run("node-state-dir-error", func(t *testing.T) {
		var hits atomic.Int64
		srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
		t.Cleanup(srv.Close)

		t.Setenv("HOME", "")
		t.Setenv("MINICLOUD_NODE_STATE_DIR", "")
		caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
		caFile := dtWrite(t, t.TempDir(), "ca.crt", caPEM)
		cfg := &config.WorkerConfig{
			WorkerID: "w1", CoordinatorURL: srv.URL,
			CAFile: caFile, TotalSlots: 1, HeartbeatInterval: time.Second,
		}
		err := worker.NewAgent(cfg, executor.NewRegistry()).Run(context.Background())
		if err == nil {
			t.Fatal("Run succeeded when nodeStateDir failed on https")
		}
		if hits.Load() != 0 {
			t.Fatalf("%d requests reached server", hits.Load())
		}
	})
}

// TestAuditDistrust_TwoDistrustsAtOnce (item 3): two concurrent Distrust calls on the same state
// directory do not race and leave the directory in the full distrusted state.
func TestAuditDistrust_TwoDistrustsAtOnce(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	caFile := dtWrite(t, t.TempDir(), "ca.crt", caPEM)
	dir := dtIdentity(t)

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range 2 {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			var out bytes.Buffer
			errs[idx] = worker.Distrust(dir, caFile, "concurrent", nil, dtNow, &out)
		}(i)
	}
	wg.Wait()

	// At least one must succeed; the other may either succeed or see no identity if it ran step 0
	// before the first wrote DISTRUSTED (both outcomes are fail-closed).
	if errs[0] != nil && errs[1] != nil {
		t.Fatalf("both concurrent Distrust calls failed: %v / %v", errs[0], errs[1])
	}
	if err := worker.CheckDistrusted(dir, caFile); !errors.Is(err, worker.ErrDistrusted) {
		t.Fatalf("CheckDistrusted = %v, want ErrDistrusted", err)
	}
	for _, f := range []string{"node.key", "node.crt", "node.key.new", "node.crt.new"} {
		if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
			t.Fatalf("%s survived concurrent Distrust", f)
		}
	}
}

// TestAuditDistrust_BlocksAgentRequestsDirectly (item 2): once DISTRUSTED exists, distrustGate
// blocks register and heartbeat before any HTTP request reaches the server.
func TestAuditDistrust_BlocksAgentRequestsDirectly(t *testing.T) {
	var hits atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)

	dir := t.TempDir()
	dtWrite(t, dir, worker.DistrustMarkerFile, []byte("ab 2026-12-22T10:00:00Z blocked\n"))
	cfg := &config.WorkerConfig{
		WorkerID: "w1", CoordinatorURL: srv.URL,
		NodeStateDir: dir, TotalSlots: 1, HeartbeatInterval: time.Second,
	}
	a := worker.NewAgent(cfg, executor.NewRegistry())
	worker.SetMarkerDirForTest(a, dir)

	if err := worker.RegisterForTest(context.Background(), a); err == nil {
		t.Fatal("RegisterForTest succeeded after marker")
	}
	if err := worker.SendHeartbeatForTest(context.Background(), a); err == nil {
		t.Fatal("SendHeartbeatForTest succeeded after marker")
	}
	if hits.Load() != 0 {
		t.Fatalf("%d requests reached coordinator after marker", hits.Load())
	}
}
