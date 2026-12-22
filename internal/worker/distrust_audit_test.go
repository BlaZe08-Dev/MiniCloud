package worker_test

// Audit tests for V3-5j (worker distrust, ADR-0028 Section 21).

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/pem"
	"errors"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// dtFaults makes the named Distrust operations fail: n > 0 fails the first n tries, n < 0 every try.
func dtFaults(faults map[string]int) func() {
	left := maps.Clone(faults)
	var mu sync.Mutex
	return worker.SetDistrustFaultForTest(func(op string) error {
		mu.Lock()
		defer mu.Unlock()
		if n := left[op]; n != 0 {
			left[op] = n - 1
			return errors.New("simulated ENOSPC")
		}
		return nil
	})
}

// TestAuditDistrust_WriteFailureStillDistrusts (F-V3-5j-audit-1, fix round 1): on a failed list
// write, marker write or removal, distrust still runs every step: an empty marker stands in for a
// full one, the node key always goes, failed writes are retried once after the removals, and any
// step that still failed makes it return an error naming the step and what to do (exit 1). A second
// run with the space back ends fully distrusted.
func TestAuditDistrust_WriteFailureStillDistrusts(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	caFile := dtWrite(t, t.TempDir(), "ca.crt", caPEM)
	for _, tc := range []struct {
		name    string
		faults  map[string]int
		wantErr string // "" = success
		marker  string // "full", "empty" or "none"
		list    bool
		left    []string // identity files still there
		blocked bool     // startup refused right after
	}{
		{"list-fails", map[string]int{"list": -1}, "distrusted-cas", "full", false, nil, true},
		{"marker-fails", map[string]int{"marker": -1}, "DISTRUSTED", "empty", true, nil, true},
		{"no-marker-at-all", map[string]int{"marker": -1, "empty-marker": -1}, "DISTRUSTED", "none", true, nil, true},
		{"both-fail", map[string]int{"list": -1, "marker": -1}, "2 step(s) failed", "empty", false, nil, true},
		{"nothing-writable", map[string]int{"list": -1, "marker": -1, "empty-marker": -1}, "node.crt: kept", "none", false, []string{"node.crt"}, false},
		{"removal-fails", map[string]int{"remove node.key": -1}, "removing", "full", true, []string{"node.key"}, true},
		{"retry-succeeds", map[string]int{"list": 1, "marker": 1, "empty-marker": 1}, "", "full", true, nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := dtIdentity(t)
			restore := dtFaults(tc.faults)
			err := worker.Distrust(dir, caFile, "disk full", nil, dtNow, io.Discard)
			restore()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("distrust = %v, want success", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.wantErr) || !strings.Contains(err.Error(), "systemctl stop") ||
				!strings.Contains(err.Error(), "run this same command again") {
				t.Fatalf("distrust = %v, want an error naming %q and what to do", err, tc.wantErr)
			}
			info, merr := os.Stat(filepath.Join(dir, worker.DistrustMarkerFile))
			switch got := map[bool]string{true: "none"}[merr != nil]; {
			case got == "none" && tc.marker != "none", got == "" && tc.marker == "none",
				got == "" && (info.Size() == 0) != (tc.marker == "empty"):
				t.Fatalf("marker = %v %v, want %s", info, merr, tc.marker)
			}
			if _, lerr := os.Stat(filepath.Join(dir, worker.DistrustedCAsFile)); (lerr == nil) != tc.list {
				t.Fatalf("list exists = %v, want %v", lerr == nil, tc.list)
			}
			for _, f := range []string{"node.key", "node.crt", "node.key.new", "node.crt.new"} {
				_, ferr := os.Lstat(filepath.Join(dir, f))
				if (ferr == nil) != slices.Contains(tc.left, f) {
					t.Fatalf("%s exists = %v, want %v", f, ferr == nil, slices.Contains(tc.left, f))
				}
			}
			if err := worker.CheckDistrusted(dir, caFile); errors.Is(err, worker.ErrDistrusted) != tc.blocked {
				t.Fatalf("startup = %v, want refused %v", err, tc.blocked)
			}
			if err := worker.Distrust(dir, caFile, "disk full", nil, dtNow, io.Discard); err != nil {
				t.Fatalf("second run = %v", err)
			}
			dtWantDistrusted(t, dir, caPEM)
		})
	}
}

// TestAuditDistrust_HalfWrittenListLine: a last line of distrusted-cas left half written by a failed
// append does not swallow the next fingerprint.
func TestAuditDistrust_HalfWrittenListLine(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	caFile := dtWrite(t, t.TempDir(), "ca.crt", caPEM)
	fp := worker.CAFingerprints(caPEM)[0]
	for _, half := range []string{"0123abcd 2026-12-2", fp[:20]} {
		dir := dtIdentity(t)
		if err := os.WriteFile(filepath.Join(dir, worker.DistrustedCAsFile), []byte(half), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := worker.Distrust(dir, caFile, "", nil, dtNow, io.Discard); err != nil {
			t.Fatal(err)
		}
		list, _ := os.ReadFile(filepath.Join(dir, worker.DistrustedCAsFile))
		if want := half + "\n" + fp + " " + dtNow.Format(time.RFC3339) + " no reason given\n"; string(list) != want {
			t.Fatalf("list = %q, want %q", list, want)
		}
		if err := os.Remove(filepath.Join(dir, worker.DistrustMarkerFile)); err != nil {
			t.Fatal(err)
		}
		if err := worker.CheckDistrusted(dir, caFile); !errors.Is(err, worker.ErrDistrusted) {
			t.Fatalf("startup with only the list = %v, want distrusted", err)
		}
	}
}

// TestAuditDistrust_EmptyMarkerStopsRunningWorker: when only the empty marker could be written, a
// running worker still stops with the distrusted error (exit 78) within 2 s.
func TestAuditDistrust_EmptyMarkerStopsRunningWorker(t *testing.T) {
	srv := httptest.NewTLSServer(http.NotFoundHandler())
	t.Cleanup(srv.Close)
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	caFile := dtWrite(t, t.TempDir(), "ca.crt", caPEM)
	c := &dtCoord{}
	ts := httptest.NewServer(c)
	t.Cleanup(ts.Close)
	dir := dtIdentity(t)
	cfg := &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: ts.URL, TotalSlots: 1, HeartbeatInterval: time.Hour, NodeStateDir: dir}
	done := make(chan error, 1)
	go func() { done <- worker.NewAgent(cfg, executor.NewRegistry()).Run(context.Background()) }()
	time.Sleep(200 * time.Millisecond)
	restore := dtFaults(map[string]int{"list": -1, "marker": -1})
	err := worker.Distrust(dir, caFile, "", nil, dtNow, io.Discard)
	restore()
	if err == nil {
		t.Fatal("distrust succeeded with both writes failing")
	}
	if info, serr := os.Stat(filepath.Join(dir, worker.DistrustMarkerFile)); serr != nil || info.Size() != 0 {
		t.Fatalf("marker = %v %v, want empty", info, serr)
	}
	select {
	case err := <-done:
		if !errors.Is(err, worker.ErrDistrusted) {
			t.Fatalf("Run = %v, want the distrusted error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return within 2 s of the empty marker")
	}
}

// TestAuditDistrust_DuringEnroll (F-V3-5j-audit-2): a distrust of the CA landing while Enroll writes
// the new pair keeps the marker, destroys the new pair and returns the distrusted error.
func TestAuditDistrust_DuringEnroll(t *testing.T) {
	srv, repo, caFile, _ := authCoordinator(t)
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := &config.WorkerConfig{CoordinatorURL: srv.URL, CAFile: caFile, NodeStateDir: dir}
	restore := worker.SetRenewStepForTest(func(s string) error {
		if s == "cert-installed" {
			if err := worker.Distrust(dir, caFile, "mid-enroll", nil, dtNow, io.Discard); err != nil {
				t.Errorf("distrust: %v", err)
			}
		}
		return nil
	})
	_, _, err := worker.Enroll(context.Background(), cfg, newEnrollToken(t, repo, nil), "n", false)
	restore()
	if err == nil || !strings.Contains(err.Error(), "this CA was distrusted") {
		t.Fatalf("enroll = %v, want the distrusted error", err)
	}
	if _, err := os.Stat(filepath.Join(dir, worker.DistrustMarkerFile)); err != nil {
		t.Fatalf("marker gone: %v", err)
	}
	for _, f := range []string{"node.key", "node.crt", "node.key.new", "node.crt.new"} {
		if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
			t.Fatalf("%s survived", f)
		}
	}
	if err := worker.CheckDistrusted(dir, caFile); !errors.Is(err, worker.ErrDistrusted) {
		t.Fatalf("startup = %v, want distrusted", err)
	}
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
