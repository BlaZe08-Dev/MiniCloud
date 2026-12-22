package worker_test

// Tests of worker distrust, the worker-side kill switch (ADR-0028 Sections 21.2, 21.4 and 21.5,
// slice V3-5j).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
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
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// dtSnapshot maps every file in dir to its mode and bytes.
func dtSnapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	ents, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	for _, e := range ents {
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		info, _ := e.Info()
		out[e.Name()] = info.Mode().String() + " " + string(raw)
	}
	return out
}

// dtIdentity writes a node identity (contents do not matter to distrust) and a half-finished
// renewal pair into a new state directory.
func dtIdentity(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"node.key", "node.crt", "node.key.new", "node.crt.new"} {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(f), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func dtWrite(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

var dtNow = time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)

// dtWantDistrusted checks the full distrusted state: marker and list 0600, every fingerprint of
// caPEM listed exactly once, no identity file left.
func dtWantDistrusted(t *testing.T, dir string, caPEM []byte) {
	t.Helper()
	for _, f := range []string{worker.DistrustMarkerFile, worker.DistrustedCAsFile} {
		info, err := os.Stat(filepath.Join(dir, f))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("%s: %v mode %v, want 0600", f, err, info)
		}
	}
	list, _ := os.ReadFile(filepath.Join(dir, worker.DistrustedCAsFile))
	for _, fp := range worker.CAFingerprints(caPEM) {
		if n := strings.Count(string(list), fp+" "); n != 1 {
			t.Fatalf("fingerprint %s listed %d times, want 1:\n%s", fp, n, list)
		}
	}
	for _, f := range []string{"node.key", "node.crt", "node.key.new", "node.crt.new"} {
		if _, err := os.Lstat(filepath.Join(dir, f)); err == nil {
			t.Fatalf("%s still exists", f)
		}
	}
}

// TestDistrust_WritesStateTwiceSame (Section 21.5 item 1): distrust writes the marker and the CA
// fingerprint (0600), deletes node.key, node.crt and the half-finished renewal pair, and a second run
// leaves every file byte for byte as the first did.
func TestDistrust_WritesStateTwiceSame(t *testing.T) {
	ca := pkitest.NewCA(t, dtNow)
	dir := dtIdentity(t)
	caFile := dtWrite(t, t.TempDir(), "ca.crt", ca.CertPEM)
	var out bytes.Buffer
	if err := worker.Distrust(dir, caFile, "coordinator compromised", nil, dtNow, &out); err != nil {
		t.Fatal(err)
	}
	dtWantDistrusted(t, dir, ca.CertPEM)
	marker, _ := os.ReadFile(filepath.Join(dir, worker.DistrustMarkerFile))
	if want := worker.CAFingerprints(ca.CertPEM)[0] + " 2026-12-22T10:00:00Z coordinator compromised\n"; string(marker) != want {
		t.Fatalf("marker %q, want %q", marker, want)
	}
	if !strings.Contains(out.String(), "worker enroll --token-file") || !strings.Contains(out.String(), "state directory: "+dir) {
		t.Fatalf("output names no undo or no state directory:\n%s", out.String())
	}
	first := dtSnapshot(t, dir)
	if err := worker.Distrust(dir, caFile, "again", nil, dtNow.Add(time.Hour), io.Discard); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if second := dtSnapshot(t, dir); !mapsEqual(first, second) {
		t.Fatalf("second run changed the state:\nfirst  %v\nsecond %v", first, second)
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// TestDistrust_CAFileForms (Section 21.5 item 2): a CA file with two certificates records both; the
// same CA re-encoded (CRLF line breaks, text between blocks, another order, bundled with a new CA)
// is still refused at startup (no marker) and by worker enroll, which sends nothing. A CA file with no
// certificate is refused and nothing is written.
func TestDistrust_CAFileForms(t *testing.T) {
	a, b, fresh := pkitest.NewCA(t, dtNow), pkitest.NewOtherCA(t, dtNow), pkitest.NewOtherCA(t, dtNow)
	bundle := append(append([]byte{}, a.CertPEM...), b.CertPEM...)
	dir := dtIdentity(t)
	tmp := t.TempDir()
	if err := worker.Distrust(dir, dtWrite(t, tmp, "bundle.crt", bundle), "", nil, dtNow, io.Discard); err != nil {
		t.Fatal(err)
	}
	dtWantDistrusted(t, dir, bundle)
	if n := len(worker.CAFingerprints(bundle)); n != 2 {
		t.Fatalf("bundle has %d fingerprints, want 2", n)
	}
	if err := os.Remove(filepath.Join(dir, worker.DistrustMarkerFile)); err != nil { // only the list decides below
		t.Fatal(err)
	}

	var hits atomic.Int64
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1) }))
	t.Cleanup(srv.Close)
	for name, pemData := range map[string][]byte{
		"crlf":          bytes.ReplaceAll(a.CertPEM, []byte("\n"), []byte("\r\n")),
		"text-between":  append(append([]byte("issuer: old\n"), b.CertPEM...), append([]byte("\n# comment\n"), a.CertPEM...)...),
		"other-order":   append(append([]byte{}, b.CertPEM...), a.CertPEM...),
		"with-new-ca":   append(append([]byte{}, fresh.CertPEM...), b.CertPEM...),
		"only-second":   b.CertPEM,
		"original-file": bundle,
	} {
		caFile := dtWrite(t, tmp, name+".crt", pemData)
		if err := worker.CheckDistrusted(dir, caFile); !errors.Is(err, worker.ErrDistrusted) {
			t.Errorf("%s: startup check = %v, want distrusted", name, err)
		}
		cfg := &config.WorkerConfig{CoordinatorURL: srv.URL, CAFile: caFile, NodeStateDir: dir}
		if _, _, err := worker.Enroll(context.Background(), cfg, "mce_x", "n", false); err == nil || !strings.Contains(err.Error(), "this CA was distrusted on 2026-12-22T10:00:00Z; install the new CA first") {
			t.Errorf("%s: enroll = %v, want the distrusted-CA refusal", name, err)
		}
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("%d requests reached the coordinator from a refused enroll", n)
	}
	// Control: a CA not on the list passes the startup check.
	if err := worker.CheckDistrusted(dir, dtWrite(t, tmp, "fresh.crt", fresh.CertPEM)); err != nil {
		t.Fatalf("fresh CA: startup check = %v, want nil", err)
	}

	// No certificate: refused, nothing written.
	clean := dtIdentity(t)
	before := dtSnapshot(t, clean)
	for _, junk := range [][]byte{nil, []byte("not pem"), []byte("-----BEGIN CERTIFICATE-----\nAAAA\n-----END CERTIFICATE-----\n"), a.KeyPEM} {
		err := worker.Distrust(clean, dtWrite(t, tmp, "junk.crt", junk), "", nil, dtNow, io.Discard)
		if err == nil || !strings.Contains(err.Error(), "no parsable certificate") {
			t.Errorf("CA %q: distrust = %v, want a refusal", junk, err)
		}
	}
	if after := dtSnapshot(t, clean); !mapsEqual(before, after) {
		t.Fatalf("a refused distrust changed the state directory: %v", after)
	}
}

// TestDistrust_WrongStateDir (Section 21.5 item 3, step 0): a directory with neither identity nor
// marker is refused with the message naming --state-dir and stays empty; the service's directory
// succeeds; a second run there finds the marker and succeeds again.
func TestDistrust_WrongStateDir(t *testing.T) {
	ca := pkitest.NewCA(t, dtNow)
	caFile := dtWrite(t, t.TempDir(), "ca.crt", ca.CertPEM)
	wrong := t.TempDir()
	err := worker.Distrust(wrong, caFile, "", nil, dtNow, io.Discard)
	if err == nil || err.Error() != "no node identity in "+wrong+"; pass the service's --state-dir" {
		t.Fatalf("wrong dir: %v", err)
	}
	if s := dtSnapshot(t, wrong); len(s) != 0 {
		t.Fatalf("wrong dir got files: %v", s)
	}
	right := dtIdentity(t)
	for i := range 2 {
		if err := worker.Distrust(right, caFile, "", nil, dtNow, io.Discard); err != nil {
			t.Fatalf("run %d in the service's dir: %v", i+1, err)
		}
	}
	dtWantDistrusted(t, right, ca.CertPEM)
}

// TestDistrust_OverridePaths: with MINICLOUD_NODE_CERT_FILE and MINICLOUD_NODE_KEY_FILE outside the
// state directory, those files count as the identity (step 0) and are deleted (step 3).
func TestDistrust_OverridePaths(t *testing.T) {
	ca := pkitest.NewCA(t, dtNow)
	caFile := dtWrite(t, t.TempDir(), "ca.crt", ca.CertPEM)
	state, elsewhere := t.TempDir(), t.TempDir()
	cert, key := dtWrite(t, elsewhere, "my.crt", []byte("c")), dtWrite(t, elsewhere, "my.key", []byte("k"))
	if err := worker.Distrust(state, caFile, "", []string{cert, key}, dtNow, io.Discard); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{cert, key} {
		if _, err := os.Lstat(p); err == nil {
			t.Fatalf("%s still exists", p)
		}
	}
	dtWantDistrusted(t, state, ca.CertPEM)
}

// TestDistrust_CrashBetweenSteps: distrust stopped after any of its writes or removals, then run
// again, ends in the full distrusted state; and the stopped state already refuses startup whenever
// the list was written.
func TestDistrust_CrashBetweenSteps(t *testing.T) {
	ca := pkitest.NewCA(t, dtNow)
	caFile := dtWrite(t, t.TempDir(), "ca.crt", ca.CertPEM)
	steps := []string{"list-written", "marker-written", "removed node.key", "removed node.key.new", "removed node.crt.new", "removed node.crt"}
	var seen []string
	restore := worker.SetDistrustStepForTest(func(s string) error { seen = append(seen, s); return nil })
	if err := worker.Distrust(dtIdentity(t), caFile, "", nil, dtNow, io.Discard); err != nil {
		t.Fatal(err)
	}
	restore()
	if !slices.Equal(seen, steps) {
		t.Fatalf("steps %v, want %v", seen, steps)
	}
	crash := errors.New("crash")
	for _, step := range steps {
		dir := dtIdentity(t)
		restore := worker.SetDistrustStepForTest(func(s string) error {
			if s == step {
				return crash
			}
			return nil
		})
		err := worker.Distrust(dir, caFile, "", nil, dtNow, io.Discard)
		restore()
		if !errors.Is(err, crash) {
			t.Fatalf("%s: distrust = %v, want the crash", step, err)
		}
		if err := worker.CheckDistrusted(dir, caFile); !errors.Is(err, worker.ErrDistrusted) {
			t.Fatalf("%s: startup after the crash = %v, want distrusted", step, err)
		}
		if err := worker.Distrust(dir, caFile, "", nil, dtNow, io.Discard); err != nil {
			t.Fatalf("%s: second run = %v", step, err)
		}
		dtWantDistrusted(t, dir, ca.CertPEM)
	}
}

// TestDistrust_ReasonValidated: a reason that would break the one-line format is refused before
// anything is written.
func TestDistrust_ReasonValidated(t *testing.T) {
	ca := pkitest.NewCA(t, dtNow)
	caFile := dtWrite(t, t.TempDir(), "ca.crt", ca.CertPEM)
	dir := dtIdentity(t)
	before := dtSnapshot(t, dir)
	for _, r := range []string{"a\nb", "tab\there", strings.Repeat("x", worker.MaxDistrustReasonBytes+1), "\xff"} {
		if err := worker.Distrust(dir, caFile, r, nil, dtNow, io.Discard); err == nil {
			t.Errorf("reason %q accepted", r)
		}
	}
	if after := dtSnapshot(t, dir); !mapsEqual(before, after) {
		t.Fatal("a refused reason changed the state directory")
	}
	if err := worker.Distrust(dir, caFile, strings.Repeat("x", worker.MaxDistrustReasonBytes), nil, dtNow, io.Discard); err != nil {
		t.Fatalf("reason at the limit: %v", err)
	}
}

// dtCountingServer is a TLS server that counts every request, and a CA file that trusts it.
func dtCountingServer(t *testing.T) (*httptest.Server, string, *atomic.Int64) {
	t.Helper()
	var hits atomic.Int64
	srv, _, caFile, _ := authCoordinator(t)
	inner := srv.Config.Handler
	srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); inner.ServeHTTP(w, r) })
	return srv, caFile, &hits
}

// TestDistrust_StartupRefuses (Section 21.5 items 4 and 5): Run with the marker, or with no marker
// but a CA file holding a listed certificate, returns the distrusted error before any request: the
// coordinator counts zero. Control: the same setup with neither reaches the coordinator.
func TestDistrust_StartupRefuses(t *testing.T) {
	for _, tc := range []struct {
		name           string
		marker, listed bool
	}{{"marker", true, false}, {"listed-ca", false, true}, {"both", true, true}, {"control", false, false}} {
		t.Run(tc.name, func(t *testing.T) {
			srv, caFile, hits := dtCountingServer(t)
			dir := t.TempDir()
			if tc.marker {
				dtWrite(t, dir, worker.DistrustMarkerFile, []byte("ab 2026-12-22T10:00:00Z why\n"))
			}
			if tc.listed {
				raw, _ := os.ReadFile(caFile)
				dtWrite(t, dir, worker.DistrustedCAsFile, []byte(worker.CAFingerprints(raw)[0]+" 2026-12-22T10:00:00Z why\n"))
			}
			cfg := &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: srv.URL, CAFile: caFile, TotalSlots: 1,
				HeartbeatInterval: time.Second, NodeStateDir: dir}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			err := worker.NewAgent(cfg, executor.NewRegistry()).Run(ctx)
			if tc.name == "control" {
				if errors.Is(err, worker.ErrDistrusted) || hits.Load() != 0 {
					t.Fatalf("control: Run = %v with %d requests; want the missing node certificate refusal before any request", err, hits.Load())
				}
				return
			}
			var de *worker.DistrustedError
			if !errors.As(err, &de) || de.Error() != "worker distrusted: 2026-12-22T10:00:00Z why; re-enroll with a new CA (worker enroll)" {
				t.Fatalf("Run = %v, want the distrusted error", err)
			}
			if n := hits.Load(); n != 0 {
				t.Fatalf("%d requests reached the coordinator", n)
			}
		})
	}
}

// dtCoord is a recording fake coordinator: every request with its arrival time; one queue of
// assignments for /poll.
type dtCoord struct {
	mu    sync.Mutex
	reqs  []dtReq
	queue []*coordinator.WorkAssignment
}

type dtReq struct {
	path string
	at   time.Time
}

func (c *dtCoord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	_, _ = io.ReadAll(r.Body)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.reqs = append(c.reqs, dtReq{r.URL.Path, time.Now()})
	switch p := r.URL.Path; {
	case strings.HasSuffix(p, "/renew"):
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "RENEWED", "cancel_requested": false})
	case strings.HasSuffix(p, "/poll"):
		if len(c.queue) == 0 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		a := c.queue[0]
		c.queue = c.queue[1:]
		_ = json.NewEncoder(w).Encode(map[string]any{"assignment": a})
	}
}

func (c *dtCoord) snapshot() []dtReq {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.reqs)
}

// dtStopper stands in for the container task: on cancel it takes stopFor to stop (the executor's
// stop path), then records that it stopped.
type dtStopper struct {
	started chan struct{}
	stopFor time.Duration
	stopped atomic.Bool
}

func (s *dtStopper) Name() string          { return "stopper" }
func (s *dtStopper) Validate([]byte) error { return nil }
func (s *dtStopper) Execute(ctx context.Context, _ []byte) (string, error) {
	close(s.started)
	<-ctx.Done()
	time.Sleep(s.stopFor)
	s.stopped.Store(true)
	return "", ctx.Err()
}

// dtMarkerTask writes the marker once the stopper runs and returns a result at that moment.
type dtMarkerTask struct {
	dir       string
	wait      chan struct{}
	writtenAt atomic.Pointer[time.Time]
}

func (m *dtMarkerTask) Name() string          { return "marker" }
func (m *dtMarkerTask) Validate([]byte) error { return nil }
func (m *dtMarkerTask) Execute(context.Context, []byte) (string, error) {
	<-m.wait
	time.Sleep(150 * time.Millisecond) // let some heartbeats go first (the control below)
	if err := os.WriteFile(filepath.Join(m.dir, worker.DistrustMarkerFile), []byte("ab 2026-12-22T10:00:00Z test\n"), 0o600); err != nil {
		return "", err
	}
	now := time.Now()
	m.writtenAt.Store(&now)
	return "result ready", nil
}

// TestDistrust_RunningAgentSendsNothingMore (Section 21.5 item 6, and the container stop path): a
// running agent with one attempt in progress (the stopper) and another whose result is ready at the
// instant the marker appears returns the distrusted error within 2 s of the marker. No result is ever
// delivered, and no request of any kind (heartbeat every 20 ms, poll, renew, decline) arrives later
// than 50 ms after the marker was written; 50 ms covers a request already on the wire when the marker
// was written. The stopper's stop completes before Run returns.
func TestDistrust_RunningAgentSendsNothingMore(t *testing.T) {
	c := &dtCoord{}
	ts := httptest.NewServer(c)
	t.Cleanup(ts.Close)
	dir := t.TempDir()
	stopper := &dtStopper{started: make(chan struct{}), stopFor: 300 * time.Millisecond}
	mark := &dtMarkerTask{dir: dir, wait: stopper.started}
	reg := executor.NewRegistry()
	reg.Register(stopper)
	reg.Register(mark)
	asg := func(id, task string) *coordinator.WorkAssignment {
		return &coordinator.WorkAssignment{JobID: "job_" + id, AttemptID: id, LeaseToken: "tok", TaskType: task,
			Payload: json.RawMessage(`{}`), TimeoutSeconds: 60, LeaseDurationSeconds: 3}
	}
	c.queue = []*coordinator.WorkAssignment{asg("att_stop", "stopper"), asg("att_mark", "marker")}
	cfg := &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: ts.URL, TotalSlots: 2,
		HeartbeatInterval: 20 * time.Millisecond, NodeStateDir: dir}
	done := make(chan error, 1)
	go func() { done <- worker.NewAgent(cfg, reg).Run(context.Background()) }()

	var err error
	select {
	case err = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("Run did not return")
	}
	returned := time.Now()
	written := mark.writtenAt.Load()
	if written == nil {
		t.Fatalf("the marker was never written; Run = %v", err)
	}
	if !errors.Is(err, worker.ErrDistrusted) {
		t.Fatalf("Run = %v, want the distrusted error", err)
	}
	if d := returned.Sub(*written); d > 2*time.Second {
		t.Fatalf("Run returned %v after the marker, want within 2 s", d)
	}
	if !stopper.stopped.Load() {
		t.Fatal("Run returned before the running attempt's stop path finished")
	}
	var heartbeats int
	for _, r := range c.snapshot() {
		if strings.HasSuffix(r.path, "/heartbeat") && r.at.Before(*written) {
			heartbeats++
		}
		if strings.HasSuffix(r.path, "/result") || strings.HasSuffix(r.path, "/decline") {
			t.Errorf("%s sent at %v (marker at %v)", r.path, r.at, *written)
		}
		if r.at.After(written.Add(50 * time.Millisecond)) {
			t.Errorf("%s sent %v after the marker", r.path, r.at.Sub(*written))
		}
	}
	if heartbeats == 0 {
		t.Fatal("control: no heartbeat before the marker, so the check above proves nothing")
	}
}

// TestDistrust_RenewalDuringDistrust: a certificate renewal in flight while distrust runs never
// brings the identity back. Distrust runs at each step of the renewal's write; afterwards no node key,
// certificate or pending file exists, startup is refused, and the renewal reports the distrust.
func TestDistrust_RenewalDuringDistrust(t *testing.T) {
	srv, repo, caFile, iss := authCoordinator(t)
	for _, step := range []string{"key-written", "cert-written", "key-installed", "cert-installed"} {
		cfg, _ := approvedNodeOnDisk(t, srv.URL, caFile, repo, iss, 61*24*time.Hour)
		a := worker.NewAgent(cfg, executor.NewRegistry())
		if err := worker.SetupTLSForTest(a); err != nil {
			t.Fatal(err)
		}
		worker.SetMarkerDirForTest(a, cfg.NodeStateDir)
		var once sync.Once
		restore := worker.SetRenewStepForTest(func(s string) error {
			if s == step {
				once.Do(func() {
					if err := worker.Distrust(cfg.NodeStateDir, caFile, "", nil, time.Now(), io.Discard); err != nil {
						t.Errorf("%s: distrust: %v", step, err)
					}
				})
			}
			return nil
		})
		err := worker.RenewNodeCertForTest(context.Background(), a)
		restore()
		if err == nil || !strings.Contains(err.Error(), "distrusted") {
			t.Fatalf("%s: renewal = %v, want the distrust reported", step, err)
		}
		raw, _ := os.ReadFile(caFile)
		dtWantDistrusted(t, cfg.NodeStateDir, raw)
		if err := worker.CheckDistrusted(cfg.NodeStateDir, caFile); !errors.Is(err, worker.ErrDistrusted) {
			t.Fatalf("%s: startup = %v", step, err)
		}
	}
}

// TestDistrust_EnrollNewCAClearsMarker (Section 21.5 item 7, Section 21.4): after distrust, enroll
// against the old CA is refused; against a new coordinator's CA it succeeds, removes the marker and
// keeps the list, and the startup check then passes.
func TestDistrust_EnrollNewCAClearsMarker(t *testing.T) {
	oldSrv, _, oldCA, _ := authCoordinator(t)
	newSrv, newRepo, newCA, _ := authCoordinator(t)
	dir := dtIdentity(t)
	if err := worker.Distrust(dir, oldCA, "compromised", nil, dtNow, io.Discard); err != nil {
		t.Fatal(err)
	}
	listBefore, _ := os.ReadFile(filepath.Join(dir, worker.DistrustedCAsFile))
	ctx := context.Background()
	oldCfg := &config.WorkerConfig{CoordinatorURL: oldSrv.URL, CAFile: oldCA, NodeStateDir: dir}
	if _, _, err := worker.Enroll(ctx, oldCfg, "mce_x", "n", false); err == nil || !strings.Contains(err.Error(), "install the new CA first") {
		t.Fatalf("enroll with the old CA = %v, want refused", err)
	}
	newCfg := &config.WorkerConfig{CoordinatorURL: newSrv.URL, CAFile: newCA, NodeStateDir: dir}
	if _, _, err := worker.Enroll(ctx, newCfg, newEnrollToken(t, newRepo, nil), "n", false); err != nil {
		t.Fatalf("enroll with the new CA: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(dir, worker.DistrustMarkerFile)); err == nil {
		t.Fatal("the marker survived a successful enrollment")
	}
	if listAfter, _ := os.ReadFile(filepath.Join(dir, worker.DistrustedCAsFile)); !bytes.Equal(listBefore, listAfter) {
		t.Fatalf("the list changed: %q -> %q", listBefore, listAfter)
	}
	if err := worker.CheckDistrusted(dir, newCA); err != nil {
		t.Fatalf("startup with the new CA = %v", err)
	}
	if err := worker.CheckDistrusted(dir, oldCA); !errors.Is(err, worker.ErrDistrusted) {
		t.Fatalf("startup with the old CA = %v, want still distrusted", err)
	}
}

// TestDistrust_WatcherStopsQuietAgent (Section 21.5 item 6, the once-per-second check): an agent that
// sends nothing while its one attempt runs (one slot, so no poll; hourly heartbeat; 30 s lease, so
// renewals every 10 s) still sees the marker through the periodic stat: the attempt is cancelled
// and Run returns the distrusted error within 2 s, with no request after the marker.
func TestDistrust_WatcherStopsQuietAgent(t *testing.T) {
	c := &dtCoord{}
	ts := httptest.NewServer(c)
	t.Cleanup(ts.Close)
	dir := t.TempDir()
	stopper := &dtStopper{started: make(chan struct{})}
	reg := executor.NewRegistry()
	reg.Register(stopper)
	c.queue = []*coordinator.WorkAssignment{{JobID: "job_q", AttemptID: "att_q", LeaseToken: "tok", TaskType: "stopper",
		Payload: json.RawMessage(`{}`), TimeoutSeconds: 600, LeaseDurationSeconds: 30}}
	cfg := &config.WorkerConfig{WorkerID: "w1", CoordinatorURL: ts.URL, TotalSlots: 1, HeartbeatInterval: time.Hour, NodeStateDir: dir}
	done := make(chan error, 1)
	go func() { done <- worker.NewAgent(cfg, reg).Run(context.Background()) }()
	<-stopper.started
	time.Sleep(100 * time.Millisecond)
	dtWrite(t, dir, worker.DistrustMarkerFile, []byte("ab 2026-12-22T10:00:00Z quiet\n"))
	written := time.Now()
	select {
	case err := <-done:
		if !errors.Is(err, worker.ErrDistrusted) {
			t.Fatalf("Run = %v, want the distrusted error", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Run did not return within 2 s of the marker")
	}
	if !stopper.stopped.Load() {
		t.Fatal("the running attempt was not cancelled")
	}
	for _, r := range c.snapshot() {
		if r.at.After(written) {
			t.Errorf("%s sent after the marker", r.path)
		}
	}
}
