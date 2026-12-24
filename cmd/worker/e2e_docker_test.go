//go:build docker

package main

// ADR-0025 Section 7.4 end-to-end test and ADR-0024 Section 13.1 item 15 (V3-2g), on mcworker's
// rootless daemon. Run only through make test-docker: the T1 wrapper runs this test binary as
// mcworker with a fixed environment (no Go toolchain, no database URL, the owner's home unreadable),
// so the test cannot build cmd/worker. It runs the real cmd/worker main() instead: TestMain re-executes
// this binary with mcE2EMain=1, and the child runs main() of this package unchanged, as its own OS
// process (enroll, then the worker), which the test SIGKILLs.
//
// The coordinator runs in this process: the real api.Server and coordinator.Service with auth on, a
// throwaway CA (pkitest), TLS 1.3, the container setting true (coordinator.NewTaskRegistry as
// cmd/coordinator builds it), and the in-memory repository. cmd/coordinator refuses auth on with the
// memory driver at startup (config), and that refusal stays; the wrapper passes no database URL.
//
// The real worker cannot set the code-only test_run label, so every container of this run is found by
// its io.minicloud.worker_id label, a per-run random worker ID; the end check asserts none remains.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/api"
	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki"
	"github.com/BlaZe08-Dev/MiniCloud/internal/pki/pkitest"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// e2eImage is the pinned busybox of the other docker-tag tests (pre-pulled by the owner).
const e2eImage = "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"

// mcE2EMain marks a child process that runs cmd/worker main().
const mcE2EMain = "MC_E2E_WORKER_MAIN"

// e2eWorkerID is this run's worker ID (and so its container label), set by TestMain.
var e2eWorkerID string

func TestMain(m *testing.M) {
	if os.Getenv(mcE2EMain) == "1" {
		main() // the real cmd/worker; it exits non-zero itself on failure
		os.Exit(0)
	}
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	e2eWorkerID = "w-e2e-" + hex.EncodeToString(b[:])
	if err := e2ePreflight(); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL: preflight:", err)
		os.Exit(1)
	}
	fmt.Printf("worker ID (container label %s) %s, image %s\n", container.LabelWorkerID, e2eWorkerID, e2eImage)
	code := m.Run()
	if left := e2eLeft(false); left != "" {
		fmt.Fprintf(os.Stderr, "FAIL: end check: containers left with %s=%s: %q\n", container.LabelWorkerID, e2eWorkerID, left)
		// Remove only this run's containers (its own worker ID label), so a failed run leaks nothing.
		for _, name := range strings.Fields(left) {
			out, err := e2eDocker("rm", "-f", name)
			fmt.Fprintf(os.Stderr, "cleanup: docker rm -f %s: %v %s\n", name, err, out)
		}
		os.Exit(1)
	}
	fmt.Printf("end check: no container with label %s=%s remains\n", container.LabelWorkerID, e2eWorkerID)
	os.Exit(code)
}

func e2ePreflight() error {
	host := os.Getenv("DOCKER_HOST")
	if !strings.HasPrefix(host, "unix:///run/user/") {
		return fmt.Errorf("DOCKER_HOST=%q: run through make test-docker (the mcworker T1 wrapper)", host)
	}
	if out, err := e2eDocker("version", "--format", "{{.Server.Version}}"); err != nil {
		return fmt.Errorf("docker daemon at %s unreachable: %v %s", host, err, out)
	}
	if _, err := e2eDocker("image", "inspect", "--format", "{{.Id}}", e2eImage); err != nil {
		return fmt.Errorf("image %s is not in the mcworker daemon (tests never pull): docs/runbooks/mcworker-rootless-docker.md Step 6", e2eImage)
	}
	return nil
}

// e2eDocker runs the docker CLI as the runner does: absolute path, empty --config, only PATH and DOCKER_HOST.
func e2eDocker(args ...string) ([]byte, error) {
	cfg, err := os.MkdirTemp("", "mc-e2e-cfg-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(cfg)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/usr/bin/docker", append([]string{"--config", cfg}, args...)...)
	cmd.Env = []string{"PATH=/usr/bin:/bin", "DOCKER_HOST=" + os.Getenv("DOCKER_HOST")}
	return cmd.CombinedOutput()
}

// e2eLeft lists the names of this run's containers (only running ones with running).
func e2eLeft(running bool) string {
	args := []string{"ps", "--all", "--filter", "label=" + container.LabelWorkerID + "=" + e2eWorkerID, "--format", "{{.Names}}"}
	if running {
		args = append(args, "--filter", "status=running")
	}
	out, err := e2eDocker(args...)
	if err != nil {
		return "docker ps failed: " + err.Error()
	}
	return strings.TrimSpace(string(out))
}

// syncBuf collects a child's output.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

// e2eEnv is one run: the in-process coordinator and the files a worker needs.
type e2eEnv struct {
	t        *testing.T
	repo     *storage.InMemoryRepository
	svc      *coordinator.Service
	slots    int
	url      string
	caFile   string
	stateDir string
	client   *http.Client
}

// newE2EEnv starts the coordinator with auth on and the container setting true.
func newE2EEnv(t *testing.T) *e2eEnv {
	t.Helper()
	repo := storage.NewInMemoryRepository()
	return newE2EEnvWithRepo(t, repo, repo)
}

// newE2EEnvWithRepo is newE2EEnv with a separate Repository passed to coordinator.Service (e.g., to
// override reported node memory in deterministic capacity tests) while keeping repo for auth/audit.
func newE2EEnvWithRepo(t *testing.T, repo *storage.InMemoryRepository, svcRepo storage.Repository) *e2eEnv {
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
	svc := coordinator.NewService(svcRepo, scheduler.NewRoundRobinScheduler(), coordinator.NewTaskRegistry(true, true, []string{e2eImage}), 10*time.Second)
	if err := svc.SetDispatchPolicy(domain.DispatchPolicyFifoPull); err != nil {
		t.Fatal(err)
	}
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 64}, time.Minute, time.Hour)
	srv := httptest.NewUnstartedServer(api.NewServer("127.0.0.1:0", svc, api.WithLocalOnly(true), api.WithAuth(repo), api.WithNodeIssuer(iss)).Handler())
	srv.TLS = tlsCfg
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.StartTLS()
	t.Cleanup(srv.Close)
	if err := repo.CreateClient(context.Background(), &storage.APIClient{ID: "cl_admin", Name: "admin", Scopes: []string{storage.ScopeAdmin}}); err != nil {
		t.Fatal(err)
	}
	rt, err := pki.ClientTransport(srv.URL, caF.Cert)
	if err != nil {
		t.Fatal(err)
	}
	return &e2eEnv{t: t, repo: repo, svc: svc, url: srv.URL, caFile: caF.Cert, stateDir: filepath.Join(dir, "state"), client: &http.Client{Transport: rt, Timeout: 30 * time.Second}}
}

// token creates a client with scopes and returns a raw bearer token.
func (e *e2eEnv) token(name string, scopes ...string) string {
	e.t.Helper()
	ctx := context.Background()
	if err := e.repo.CreateClient(ctx, &storage.APIClient{ID: "cl_" + name, Name: name, Scopes: scopes}); err != nil {
		e.t.Fatal(err)
	}
	raw, hash, _ := storage.NewAPIToken()
	if err := e.repo.CreateToken(ctx, name, &storage.APIToken{ID: "tok_" + name, Hash: hash}, time.Hour); err != nil {
		e.t.Fatal(err)
	}
	return raw
}

// do sends one request with a bearer token and returns status and body.
func (e *e2eEnv) do(method, path, tok, body string) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest(method, e.url+path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// workerEnv is the child's whole environment: the worker settings of ADR-0025 Section 7.4.
func (e *e2eEnv) workerEnv() []string {
	return []string{
		mcE2EMain + "=1",
		"PATH=/usr/bin:/bin",
		"HOME=" + os.Getenv("HOME"),
		"MINICLOUD_COORDINATOR_URL=" + e.url,
		"MINICLOUD_CA_FILE=" + e.caFile,
		"MINICLOUD_NODE_STATE_DIR=" + e.stateDir,
		"MINICLOUD_NODE_REPORTING_ENABLED=true",
		"MINICLOUD_WORKER_ID=" + e2eWorkerID,
		fmt.Sprintf("MINICLOUD_WORKER_SLOTS=%d", max(e.slots, 1)),
		"MINICLOUD_WORKER_CONTAINER_ENABLED=true",
		"MINICLOUD_WORKER_DOCKER_HOST=" + os.Getenv("DOCKER_HOST"),
		"MINICLOUD_WORKER_CONTAINER_IMAGES=" + e2eImage,
	}
}

// child starts cmd/worker main() with args in a new process.
func (e *e2eEnv) child(out *syncBuf, args ...string) *exec.Cmd {
	e.t.Helper()
	self, err := os.Executable()
	if err != nil {
		e.t.Fatal(err)
	}
	cmd := exec.Command(self, args...)
	cmd.Env = e.workerEnv()
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() {
		if cmd.ProcessState == nil {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	return cmd
}

// enrollAndApprove runs `worker enroll` in a child with a one-time enrollment token, then approves
// the pending node credential with its fingerprint, as `mc admin node approve` does.
func (e *e2eEnv) enrollAndApprove() {
	e.t.Helper()
	ctx := context.Background()
	raw, hash, _ := storage.NewEnrollToken()
	if err := e.repo.CreateEnrollToken(ctx, &storage.EnrollmentToken{ID: "et_e2e", Hash: hash, CreatedBy: "cl_admin"}, time.Hour); err != nil {
		e.t.Fatal(err)
	}
	tokFile := filepath.Join(e.t.TempDir(), "enroll-token")
	if err := os.WriteFile(tokFile, []byte(raw), 0o600); err != nil {
		e.t.Fatal(err)
	}
	var out syncBuf
	cmd := e.child(&out, "enroll", "--token-file", tokFile, "--display-name", "e2e")
	if err := cmd.Wait(); err != nil {
		e.t.Fatalf("worker enroll: %v\n%s", err, out.String())
	}
	creds, err := e.repo.ListNodeCredentials(ctx)
	if err != nil || len(creds) != 1 || creds[0].State != storage.NodeStatePending {
		e.t.Fatalf("after enroll: credentials %+v err %v, want one pending", creds, err)
	}
	if _, err := e.repo.ApproveNodeCredential(ctx, creds[0].NodeID, creds[0].Fingerprint, "cl_admin"); err != nil {
		e.t.Fatal(err)
	}
}

// startWorker starts the worker and waits until this process has registered (its own log line, not
// a registration left by an earlier process) advertising container.
func (e *e2eEnv) startWorker() (*exec.Cmd, *syncBuf) {
	e.t.Helper()
	out := &syncBuf{}
	cmd := e.child(out)
	waitFor(e.t, 2*time.Minute, "worker registered advertising container", out, func() bool {
		if !strings.Contains(out.String(), "worker successfully registered with coordinator") {
			return false
		}
		w, err := e.repo.GetWorker(context.Background(), e2eWorkerID)
		return err == nil && slices.Contains(w.SupportedTasks, container.TaskName)
	})
	if !strings.Contains(out.String(), "container task advertised: self-check passed") {
		e.t.Fatalf("worker registered without the self-check line:\n%s", out.String())
	}
	return cmd, out
}

func waitFor(t *testing.T, limit time.Duration, what string, out *syncBuf, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for: %s\nworker output:\n%s", limit, what, out.String())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (e *e2eEnv) job(tok, id string) map[string]any {
	e.t.Helper()
	st, body := e.do("GET", "/v1/jobs/"+id, tok, "")
	if st != 200 {
		e.t.Fatalf("GET job %s: %d %s", id, st, body)
	}
	var m map[string]any
	_ = json.Unmarshal([]byte(body), &m)
	return m
}

func errorCode(body string) string {
	var e struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal([]byte(body), &e)
	return e.Error.Code
}

// TestDocker_E2E_ContainerJobAuthOn (ADR-0025 Section 7.4 last bullet; Section 11 row "container end
// to end and its negatives"): a worker enrolled with a one-time token and approved runs with the
// container task enabled under mcworker; a client with container:submit submits a busybox job by
// digest and it reaches SUCCEEDED with the expected output; one container.submitted audit row names
// the client. Negative controls in the same run: a client without the scope gets 403 FORBIDDEN and
// nothing is stored; an off coordinator (registry and config as cmd/coordinator builds them) answers
// 400 UNKNOWN_TASK_TYPE, and off with the container setting true is refused at startup.
//
// Then ADR-0024 Section 13.1 item 15: the real worker process is SIGKILLed while its container runs;
// the container survives the kill (the case is real), and the restarted worker's startup reaper
// removes it before the worker advertises container again. The end check finds nothing left.
func TestDocker_E2E_ContainerJobAuthOn(t *testing.T) {
	e := newE2EEnv(t)
	e.enrollAndApprove()
	wk, out := e.startWorker()

	granted := e.token("granted", storage.ScopeJobsSubmit, storage.ScopeJobsRead, storage.ScopeContainerSubmit)
	plain := e.token("plain", storage.DefaultClientScopes...)
	job := `{"task_type":"container","payload":{"image":"` + e2eImage + `","command":["echo","hello-from-container"]},` +
		`"requirements":{"memory_mb":64},"timeout_seconds":60,"max_attempts":1}`

	// Negative control 1: no container:submit.
	if st, body := e.do("POST", "/v1/jobs", plain, job); st != 403 || errorCode(body) != "FORBIDDEN" {
		t.Fatalf("client without container:submit: %d %s, want 403 FORBIDDEN", st, body)
	}

	st, body := e.do("POST", "/v1/jobs", granted, job)
	if st != 201 {
		t.Fatalf("submit: %d %s", st, body)
	}
	var sub struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(body), &sub)
	waitFor(t, 2*time.Minute, "job "+sub.ID+" SUCCEEDED", out, func() bool {
		s := e.job(granted, sub.ID)["state"]
		if s == "FAILED" || s == "CANCELLED" {
			t.Fatalf("job ended %v: %v\nworker output:\n%s", s, e.job(granted, sub.ID), out.String())
		}
		return s == "SUCCEEDED"
	})
	st, body = e.do("GET", "/v1/jobs/"+sub.ID+"/attempts", granted, "")
	var atts struct {
		Attempts []struct {
			State    string `json:"state"`
			Output   string `json:"output"`
			ExitCode int    `json:"exit_code"`
			WorkerID string `json:"worker_id"`
		} `json:"attempts"`
	}
	_ = json.Unmarshal([]byte(body), &atts)
	if st != 200 || len(atts.Attempts) != 1 || atts.Attempts[0].Output != "hello-from-container\n" ||
		atts.Attempts[0].ExitCode != 0 || atts.Attempts[0].WorkerID != e2eWorkerID {
		t.Fatalf("attempts: %d %s, want one attempt by %s with output %q", st, body, e2eWorkerID, "hello-from-container\n")
	}
	t.Logf("job %s SUCCEEDED, attempt output %q", sub.ID, atts.Attempts[0].Output)
	evs, _ := e.repo.ListAuditEvents(context.Background(), 0, 100)
	var audits []*storage.AuditEvent
	for _, ev := range evs {
		if ev.Event == storage.AuditContainerSubmitted {
			audits = append(audits, ev)
		}
	}
	if len(audits) != 1 || audits[0].Target != sub.ID || audits[0].ActorID != "cl_granted" || audits[0].Details["image"] != e2eImage {
		t.Fatalf("container.submitted audit rows %+v, want one for %s by cl_granted", audits, sub.ID)
	}

	// Negative control 2: an off coordinator. The registry is built as cmd/coordinator builds it for
	// auth off (even with the setting true, which config refuses: checked below).
	offSvc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), coordinator.NewTaskRegistry(false, true, []string{e2eImage}), 10*time.Second)
	offSvc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 64}, time.Minute, time.Hour)
	offSrv := httptest.NewServer(api.NewServer("127.0.0.1:0", offSvc, api.WithLocalOnly(true)).Handler())
	defer offSrv.Close()
	resp, err := http.Post(offSrv.URL+"/v1/jobs", "application/json", strings.NewReader(job))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 400 || errorCode(string(b)) != "UNKNOWN_TASK_TYPE" {
		t.Fatalf("off coordinator: %d %s, want 400 UNKNOWN_TASK_TYPE", resp.StatusCode, b)
	}
	t.Setenv("MINICLOUD_AUTH_MODE", "off")
	t.Setenv("MINICLOUD_CONTAINER_JOBS_ENABLED", "true")
	t.Setenv("MINICLOUD_CONTAINER_IMAGES", e2eImage)
	if _, err := config.LoadCoordinatorConfig(); err == nil || !strings.Contains(err.Error(), "MINICLOUD_CONTAINER_JOBS_ENABLED=true needs MINICLOUD_AUTH_MODE=on") {
		t.Fatalf("off with the container setting true: LoadCoordinatorConfig err %v, want the startup refusal", err)
	}

	// ADR-0024 Section 13.1 item 15: SIGKILL the real worker mid-container.
	long := `{"task_type":"container","payload":{"image":"` + e2eImage + `","command":["sleep","300"]},` +
		`"requirements":{"memory_mb":64},"timeout_seconds":600,"max_attempts":1}`
	if st, body := e.do("POST", "/v1/jobs", granted, long); st != 201 {
		t.Fatalf("submit long job: %d %s", st, body)
	}
	waitFor(t, 2*time.Minute, "a running container of this worker", out, func() bool { return e2eLeft(true) != "" })
	orphan := e2eLeft(true)
	if err := wk.Process.Signal(syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	if err := wk.Wait(); err == nil || !strings.Contains(err.Error(), "killed") {
		t.Fatalf("worker after SIGKILL: wait = %v, want killed", err)
	}
	time.Sleep(2 * time.Second)
	if got := e2eLeft(true); got != orphan {
		t.Fatalf("after SIGKILL the container should still run (no stop path ran): running %q, want %q", got, orphan)
	}
	t.Logf("worker SIGKILLed; orphan %s still running", orphan)

	restarted, out2 := e.startWorker() // registration with container happens after the startup reaper
	if left := e2eLeft(false); left != "" {
		t.Fatalf("after the restart the orphan is still there: %q\nworker output:\n%s", left, out2.String())
	}
	if !strings.Contains(out2.String(), "startup reaper removed containers") {
		t.Fatalf("the restarted worker did not report the startup reaper removal:\n%s", out2.String())
	}
	t.Logf("restarted worker's startup reaper removed %s", orphan)

	if err := restarted.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- restarted.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("restarted worker exit: %v\n%s", err, out2.String())
		}
	case <-time.After(time.Minute):
		t.Fatalf("restarted worker did not stop on SIGTERM\n%s", out2.String())
	}
}
