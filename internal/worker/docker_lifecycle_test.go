//go:build docker

package worker_test

// ADR-0024 Section 11.4 lifecycle tests at worker level, on mcworker's real rootless daemon, with the
// test-only coordinator path of Section 11.1: an httptest fake coordinator compiled only under the
// docker tag. Run only through make test-docker (the T1 wrapper sets DOCKER_HOST). TestMain picks a
// random run label; every container the tests make carries io.minicloud.test_run=<label> (and
// io.minicloud.managed=1, except the one unmanaged container of TestDocker_Lifecycle_UnmanagedUntouched,
// which is the point of that test), and after the tests TestMain asserts that none remains.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// lcImage is the pinned busybox of internal/executor/container's docker tests.
const lcImage = "docker.io/library/busybox@sha256:a7dbc319b1438115a207e11930dc4bb3e643dcb3ec0bdd694bb36cd8fad289ec"

const lcWorkerID = "w_v3_1d2"

// lcRun is this run's io.minicloud.test_run value, set by TestMain.
var lcRun string

func TestMain(m *testing.M) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	lcRun = "run-" + hex.EncodeToString(b[:])
	if err := lcPreflight(); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL: preflight:", err)
		os.Exit(1)
	}
	fmt.Printf("test run label %s=%s, image %s\n", container.LabelTestRun, lcRun, lcImage)
	code := m.Run()
	if left := lcLeft(); left != "" {
		fmt.Fprintf(os.Stderr, "FAIL: end check: containers left with %s=%s: %q\n", container.LabelTestRun, lcRun, left)
		os.Exit(1)
	}
	fmt.Printf("end check: no container with label %s=%s remains\n", container.LabelTestRun, lcRun)
	os.Exit(code)
}

func lcPreflight() error {
	host := os.Getenv("DOCKER_HOST")
	if !strings.HasPrefix(host, "unix:///run/user/") {
		return fmt.Errorf("DOCKER_HOST=%q: run through make test-docker (the mcworker T1 wrapper)", host)
	}
	if out, err := dk("version", "--format", "{{.Server.Version}}"); err != nil {
		return fmt.Errorf("docker daemon at %s unreachable: %v %s", host, err, out)
	}
	if _, err := dk("image", "inspect", "--format", "{{.Id}}", lcImage); err != nil {
		return fmt.Errorf("image %s is not in the mcworker daemon (tests never pull): docs/runbooks/mcworker-rootless-docker.md Step 6", lcImage)
	}
	return nil
}

// lcLeft lists the names of the containers of this run.
func lcLeft() string {
	out, err := dk("ps", "--all", "--filter", "label="+container.LabelTestRun+"="+lcRun, "--format", "{{.Names}}")
	if err != nil {
		return "docker ps failed: " + err.Error()
	}
	return strings.TrimSpace(string(out))
}

// dk runs the docker CLI as the runner does: absolute path, empty --config, only PATH and DOCKER_HOST.
func dk(args ...string) ([]byte, error) {
	cfg, err := os.MkdirTemp("", "mc-lc-cfg-")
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

func lcExists(name string) bool {
	_, err := dk("inspect", "--format", "{{.Id}}", name)
	return err == nil
}

func lcRunning(name string) bool {
	out, err := dk("inspect", "--format", "{{.State.Status}}", name)
	return err == nil && strings.TrimSpace(string(out)) == "running"
}

// noLeftAtEnd checks, after every other cleanup of the test, that no container of this run remains.
func noLeftAtEnd(t *testing.T) {
	t.Cleanup(func() {
		if left := lcLeft(); left != "" {
			t.Errorf("containers left with %s=%s: %q", container.LabelTestRun, lcRun, left)
		}
	})
}

// lcName is an attempt ID unique to this run; its container is mc-<attempt>.
func lcName(s string) string { return lcRun + "-" + s }

// newTask is the container task on the real daemon (dockerPath overrides /usr/bin/docker).
func lcTask(t *testing.T, workerID, dockerPath, dockerHost string) *container.Task {
	t.Helper()
	if dockerPath == "" {
		dockerPath = "/usr/bin/docker"
	}
	if dockerHost == "" {
		dockerHost = os.Getenv("DOCKER_HOST")
	}
	return &container.Task{Config: container.Config{
		AllowedImages: []string{lcImage},
		DockerPath:    dockerPath,
		DockerHost:    dockerHost,
		ConfigDir:     t.TempDir(),
		WorkerID:      workerID,
		TestRun:       lcRun,
		StopGrace:     3 * time.Second,
	}}
}

// lcCoord is the fake coordinator: register, heartbeat and poll for Run, renew by the test's
// function, and every result and decline recorded.
type lcCoord struct {
	mu       sync.Mutex
	renew    func(w http.ResponseWriter, r *http.Request)
	resultSt int // status for /result; 0 means 200
	results  []map[string]any
	declines []map[string]any
	renews   int
	queue    []*coordinator.WorkAssignment
	draining bool // heartbeat answers "draining":true, as a V3-3b coordinator does for a drained worker
	polls    int
	regs     [][]string // supported_tasks of every registration
}

func (c *lcCoord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var m map[string]any
	_ = json.Unmarshal(body, &m)
	c.mu.Lock()
	p := r.URL.Path
	switch {
	case strings.HasSuffix(p, "/renew"):
		c.renews++
		h := c.renew
		c.mu.Unlock()
		if h == nil {
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "RENEWED", "cancel_requested": false})
			return
		}
		h(w, r)
		return
	case strings.HasSuffix(p, "/result"):
		c.results = append(c.results, m)
		if c.resultSt != 0 {
			w.WriteHeader(c.resultSt)
		}
	case strings.HasSuffix(p, "/decline"):
		c.declines = append(c.declines, m)
	case strings.HasSuffix(p, "/register"):
		var tasks []string
		for _, v := range m["supported_tasks"].([]any) {
			tasks = append(tasks, v.(string))
		}
		c.regs = append(c.regs, tasks)
	case strings.HasSuffix(p, "/heartbeat"):
		if c.draining {
			_, _ = w.Write([]byte(`{"draining":true,"status":"ACK"}`))
		}
	case strings.HasSuffix(p, "/poll"):
		c.polls++
		if len(c.queue) == 0 || c.draining { // a drained worker's poll is 204 (V3-3b)
			w.WriteHeader(http.StatusNoContent)
			break
		}
		a := c.queue[0]
		c.queue = c.queue[1:]
		_ = json.NewEncoder(w).Encode(map[string]any{"assignment": a})
	}
	c.mu.Unlock()
}

func (c *lcCoord) snapshot() (results, declines []map[string]any, renews int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]map[string]any(nil), c.results...), append([]map[string]any(nil), c.declines...), c.renews
}

// lcRig is an agent with the real container task, the host's memory probe, and a fake coordinator.
type lcRig struct {
	coord *lcCoord
	agent *worker.Agent
	task  *container.Task
}

func newLCRig(t *testing.T, task *container.Task, slots int) *lcRig {
	t.Helper()
	c := &lcCoord{}
	ts := httptest.NewServer(c)
	t.Cleanup(ts.Close)
	reg := executor.NewRegistry()
	reg.Register(task)
	a := worker.NewAgent(&config.WorkerConfig{WorkerID: lcWorkerID, CoordinatorURL: ts.URL, HeartbeatInterval: time.Hour, TotalSlots: slots}, reg)
	worker.SetCheckProbeForTest(a, platform.NewProbe(t.TempDir()))
	return &lcRig{coord: c, agent: a, task: task}
}

// asg is a container assignment; lease 3 s gives a 1 s renewal interval.
func lcAsg(attempt string, timeoutSeconds int, cmd ...string) *coordinator.WorkAssignment {
	raw, _ := json.Marshal(map[string]any{"image": lcImage, "command": cmd})
	mem := int64(64)
	return &coordinator.WorkAssignment{
		JobID: "job_" + attempt, AttemptID: attempt, LeaseToken: "tok", TaskType: container.TaskName,
		Payload: raw, TimeoutSeconds: timeoutSeconds, LeaseDurationSeconds: 3,
		Requirements:  &domain.Requirements{MemoryMB: &mem},
		ResourceCheck: &coordinator.ResourceCheck{MemoryReserveMB: 0, TelemetryIntervalMS: 10_000},
	}
}

// rmAtEnd removes the attempt's container when the test ends, after its assertions, so a failing
// test (or a mutant) leaves nothing behind for the end check.
func rmAtEnd(t *testing.T, a *coordinator.WorkAssignment) {
	t.Cleanup(func() { _, _ = dk("rm", "-f", "mc-"+a.AttemptID) })
}

// runAsync runs ExecuteAndReport in the background; the returned channel closes when it returns.
func (r *lcRig) runAsync(t *testing.T, ctx context.Context, a *coordinator.WorkAssignment) chan struct{} {
	rmAtEnd(t, a)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.agent.ExecuteAndReport(ctx, a)
	}()
	return done
}

func lcWaitUntil(t *testing.T, what string, d time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(d)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", d, what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func lcWaitDone(t *testing.T, done chan struct{}, d time.Duration) time.Duration {
	t.Helper()
	start := time.Now()
	select {
	case <-done:
		return time.Since(start)
	case <-time.After(d):
		t.Fatalf("ExecuteAndReport did not return within %v", d)
		return 0
	}
}

// TestDocker_Lifecycle_CancelMidRun: the renewal answers cancel_requested while sleep 300 runs; the
// task is cancelled, the stop path removes the container well inside the stop budget, and the worker
// reports the cancelled attempt's result as before (the ADR-0016 cancel path).
func TestDocker_Lifecycle_CancelMidRun(t *testing.T) {
	r := newLCRig(t, lcTask(t, lcWorkerID, "", ""), 1)
	noLeftAtEnd(t)
	a := lcAsg(lcName("lc-cancel"), 120, "sleep", "300")
	var cancelSent sync.Once
	sentAt := make(chan time.Time, 1)
	r.coord.renew = func(w http.ResponseWriter, _ *http.Request) {
		// Plain renewals until the program runs, so the cancel reaches a running container.
		cancel := lcRunning("mc-" + a.AttemptID)
		if cancel {
			cancelSent.Do(func() { sentAt <- time.Now() })
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "RENEWED", "cancel_requested": cancel})
	}
	done := r.runAsync(t, context.Background(), a)
	lcWaitDone(t, done, 30*time.Second)
	took := time.Since(<-sentAt)
	results, declines, renews := r.coord.snapshot()
	t.Logf("returned %v after the cancel answer; renews %d, results %v, declines %v", took, renews, results, declines)
	if lcExists("mc-" + a.AttemptID) {
		t.Fatal("container still exists after the cancel")
	}
	if took > container.DefaultStopBudget {
		t.Fatalf("took %v after the cancel, past the stop budget %v", took, container.DefaultStopBudget)
	}
	if len(results) != 1 || len(declines) != 0 || results[0]["error"] != context.Canceled.Error() {
		t.Fatalf("want one result with error %q (the cancel path), got results %v declines %v", context.Canceled, results, declines)
	}
}

// TestDocker_Lifecycle_Timeout: a sleep 300 job with timeout_seconds 2 ends TRANSIENT and its
// container is gone.
func TestDocker_Lifecycle_Timeout(t *testing.T) {
	r := newLCRig(t, lcTask(t, lcWorkerID, "", ""), 1)
	noLeftAtEnd(t)
	a := lcAsg(lcName("lc-timeout"), 2, "sleep", "300")
	took := lcWaitDone(t, r.runAsync(t, context.Background(), a), 2*time.Second+container.DefaultStopBudget+10*time.Second)
	results, declines, _ := r.coord.snapshot()
	t.Logf("returned after %v; results %v declines %v", took, results, declines)
	if lcExists("mc-" + a.AttemptID) {
		t.Fatal("container still exists after the timeout")
	}
	if len(results) != 1 || results[0]["error_classification"] != string(domain.ClassTransient) || results[0]["error"] != domain.ErrTaskTimeout.Error() {
		t.Fatalf("want one TRANSIENT timeout result, got %v", results)
	}
}

// TestDocker_Lifecycle_LeaseLoss: renewals answered 409 abort the task and report nothing; renewals
// that never answer are transient to the worker, so the job runs to its timeout, the container is
// removed there, and the late result is refused by the coordinator (409) and dropped.
func TestDocker_Lifecycle_LeaseLoss(t *testing.T) {
	t.Run("409", func(t *testing.T) {
		r := newLCRig(t, lcTask(t, lcWorkerID, "", ""), 1)
		noLeftAtEnd(t)
		a := lcAsg(lcName("lc-lost409"), 120, "sleep", "300")
		r.coord.renew = func(w http.ResponseWriter, _ *http.Request) {
			if !lcRunning("mc-" + a.AttemptID) {
				_ = json.NewEncoder(w).Encode(map[string]any{"status": "RENEWED", "cancel_requested": false})
				return
			}
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "STALE_ATTEMPT_REJECTED", "message": "x"}})
		}
		took := lcWaitDone(t, r.runAsync(t, context.Background(), a), 30*time.Second)
		results, declines, renews := r.coord.snapshot()
		t.Logf("returned after %v; renews %d, results %v, declines %v", took, renews, results, declines)
		if lcExists("mc-" + a.AttemptID) {
			t.Fatal("container still exists after the lease loss")
		}
		if renews == 0 || len(results) != 0 || len(declines) != 0 {
			t.Fatalf("want at least one renewal and nothing reported, got renews %d results %v declines %v", renews, results, declines)
		}
	})
	t.Run("blocked", func(t *testing.T) {
		r := newLCRig(t, lcTask(t, lcWorkerID, "", ""), 1)
		noLeftAtEnd(t)
		r.coord.renew = func(_ http.ResponseWriter, req *http.Request) { <-req.Context().Done() }
		r.coord.resultSt = http.StatusConflict
		a := lcAsg(lcName("lc-blocked"), 4, "sleep", "300")
		took := lcWaitDone(t, r.runAsync(t, context.Background(), a), 4*time.Second+container.DefaultStopBudget+10*time.Second)
		results, declines, renews := r.coord.snapshot()
		t.Logf("returned after %v; renews %d, results %v, declines %v", took, renews, results, declines)
		if lcExists("mc-" + a.AttemptID) {
			t.Fatal("container still exists after the timeout")
		}
		if renews < 2 || len(results) != 1 || results[0]["error_classification"] != string(domain.ClassTransient) || len(declines) != 0 {
			t.Fatalf("want blocked renewals, then one TRANSIENT result refused by the coordinator, got renews %d results %v declines %v", renews, results, declines)
		}
	})
}

// TestDocker_Lifecycle_Drain: Agent.Run with two slots claims two sleep 300 jobs; cancelling Run's
// context (the worker's SIGTERM path) stops both containers and Run returns inside the stop budget.
func TestDocker_Lifecycle_Drain(t *testing.T) {
	r := newLCRig(t, lcTask(t, lcWorkerID, "", ""), 2)
	noLeftAtEnd(t)
	a1, a2 := lcAsg(lcName("lc-drain1"), 120, "sleep", "300"), lcAsg(lcName("lc-drain2"), 120, "sleep", "300")
	rmAtEnd(t, a1)
	rmAtEnd(t, a2)
	r.coord.queue = []*coordinator.WorkAssignment{a1, a2}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- r.agent.Run(ctx) }()
	lcWaitUntil(t, "both containers running", time.Minute, func() bool { return lcRunning("mc-"+a1.AttemptID) && lcRunning("mc-"+a2.AttemptID) })
	cancel()
	start := time.Now()
	select {
	case err := <-done:
		t.Logf("Run returned %v after %v", err, time.Since(start))
	case <-time.After(container.DefaultStopBudget + 10*time.Second):
		t.Fatal("Run did not return after shutdown")
	}
	if took := time.Since(start); took > container.DefaultStopBudget {
		t.Fatalf("drain took %v, past the stop budget", took)
	}
	if lcExists("mc-"+a1.AttemptID) || lcExists("mc-"+a2.AttemptID) {
		t.Fatal("a container survived the drain")
	}
}

// TestDocker_Lifecycle_AgentDrain (ADR-0026 Sections 7.3 to 7.5, V3-3c): a drain reported by the
// heartbeat while sleep 4 runs leaves the container alone; the attempt commits with exit 0, the agent
// sends no poll after the drain (the fake answers a drained poll 204 as V3-3b does, so the counter is
// the check), and the stop afterwards finds no container. Control (drained=false): the same
// attempt stopped mid-run is cancelled, its container removed, and no successful result is reported,
// so the coordinator retries the job after the lease ends (ADR-0014).
func TestDocker_Lifecycle_AgentDrain(t *testing.T) {
	for _, drained := range []bool{true, false} {
		t.Run(fmt.Sprintf("drained=%v", drained), func(t *testing.T) {
			r := newLCRig(t, lcTask(t, lcWorkerID, "", ""), 2)
			noLeftAtEnd(t)
			a := lcAsg(lcName(fmt.Sprintf("lc-agentdrain-%v", drained)), 120, "sleep", "4")
			queued := lcAsg(lcName(fmt.Sprintf("lc-agentdrain-q-%v", drained)), 120, "sleep", "300")
			rmAtEnd(t, a)
			rmAtEnd(t, queued)
			r.coord.queue = []*coordinator.WorkAssignment{a}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			done := make(chan error, 1)
			go func() { done <- r.agent.Run(ctx) }()
			lcWaitUntil(t, "the container running", time.Minute, func() bool { return lcRunning("mc-" + a.AttemptID) })

			if drained {
				r.coord.mu.Lock()
				r.coord.draining = true
				r.coord.mu.Unlock()
				if err := worker.SendHeartbeatForTest(ctx, r.agent); err != nil {
					t.Fatalf("heartbeat: %v", err)
				}
				r.coord.mu.Lock()
				r.coord.queue = append(r.coord.queue, queued)
				pollsAtDrain := r.coord.polls
				r.coord.mu.Unlock()
				lcWaitUntil(t, "the result", time.Minute, func() bool { res, _, _ := r.coord.snapshot(); return len(res) > 0 })
				lcWaitUntil(t, "the slot freed", 10*time.Second, func() bool { return worker.RunningForTest(r.agent) == 0 })
				results, declines, renews := r.coord.snapshot()
				r.coord.mu.Lock()
				polls, left := r.coord.polls, len(r.coord.queue)
				r.coord.mu.Unlock()
				t.Logf("drained: results %v, declines %v, renews %d, polls at drain %d, polls now %d, queue %d", results, declines, renews, pollsAtDrain, polls, left)
				if len(results) != 1 || len(declines) != 0 || results[0]["error"] != "" || results[0]["exit_code"] != float64(0) {
					t.Fatalf("want one clean result (exit 0, no error), got results %v declines %v", results, declines)
				}
				// The loop may have had one poll in flight when the drain arrived; none after that.
				if polls > pollsAtDrain+1 || left != 1 || lcExists("mc-"+queued.AttemptID) {
					t.Fatalf("the drained worker took work: polls %d (at drain %d), queue %d", polls, pollsAtDrain, left)
				}
			}

			cancel()
			select {
			case err := <-done:
				t.Logf("Run returned %v", err)
			case <-time.After(container.DefaultStopBudget + 10*time.Second):
				t.Fatal("Run did not return after the stop")
			}
			if lcExists("mc-" + a.AttemptID) {
				t.Fatal("a container survived the stop")
			}
			if !drained {
				results, declines, _ := r.coord.snapshot()
				t.Logf("not drained, stopped mid-run: results %v, declines %v", results, declines)
				for _, res := range results {
					if res["error"] == "" {
						t.Fatalf("an attempt stopped mid-run reported success: %v", res)
					}
				}
			}
		})
	}
}

// orphan creates and starts a managed container of this run with the given worker ID and timeout
// label, the state a worker killed mid-run leaves (the runner's isolation flags included).
func lcOrphan(t *testing.T, name, workerID, timeout string, managed bool) {
	t.Helper()
	args := []string{"create", "--name", name, "--label", container.LabelTestRun + "=" + lcRun,
		"--label", container.LabelWorkerID + "=" + workerID, "--label", container.LabelTimeoutSeconds + "=" + timeout}
	if managed {
		args = append(args, "--label", container.LabelManaged+"=1")
	}
	args = append(args, "--network", "none", "--read-only", "--cap-drop", "ALL", "--security-opt", "no-new-privileges",
		"--user", "65534:65534", "--memory", "32m", "--memory-swap", "32m", "--pids-limit", "64", "--init",
		"--log-driver", "none", "--restart", "no", lcImage, "sleep", "300")
	if out, err := dk(args...); err != nil {
		t.Fatalf("create %s: %v %s", name, err, out)
	}
	t.Cleanup(func() { _, _ = dk("rm", "-f", name) })
	if out, err := dk("start", name); err != nil {
		t.Fatalf("start %s: %v %s", name, err, out)
	}
}

// TestDocker_Lifecycle_KilledThenRestarted: a running container of this worker ID with no worker
// behind it (the worker was killed); the restarted worker's startup (self-check with the startup
// reaper, then advertisement) removes it and advertises container.
func TestDocker_Lifecycle_KilledThenRestarted(t *testing.T) {
	noLeftAtEnd(t)
	name := "mc-" + lcName("lc-orphan")
	lcOrphan(t, name, lcWorkerID, "120", true)
	if !lcRunning(name) {
		t.Fatal("orphan not running")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	tasks := container.AdvertisedTasks(ctx, lcTask(t, lcWorkerID, "", ""), []string{"echo"}, true)
	t.Logf("advertised %v; orphan exists %v", tasks, lcExists(name))
	if lcExists(name) {
		t.Fatal("the restarted worker's startup left its orphan")
	}
	if len(tasks) != 2 || tasks[1] != container.TaskName {
		t.Fatalf("advertised %v, want echo and container", tasks)
	}
}

// TestDocker_Lifecycle_KilledNoRestart: the orphan of a dead worker ID (timeout label 1) is kept by a
// sibling worker's deadline reaper inside StartedAt + 1 s + 2 x lease and removed after it.
func TestDocker_Lifecycle_KilledNoRestart(t *testing.T) {
	noLeftAtEnd(t)
	name := "mc-" + lcName("lc-dead")
	lcOrphan(t, name, lcWorkerID+"_dead", "1", true)
	sibling := lcTask(t, lcWorkerID+"_sibling", "", "")
	const lease = 500 * time.Millisecond // deadline StartedAt + 2 s
	n, err := sibling.ReapExpired(context.Background(), lease)
	if err != nil || n != 0 || !lcExists(name) {
		t.Fatalf("first pass: n %d err %v; want the orphan kept inside its deadline", n, err)
	}
	time.Sleep(3 * time.Second)
	n, err = sibling.ReapExpired(context.Background(), lease)
	t.Logf("second pass: removed %d, err %v; orphan exists %v", n, err, lcExists(name))
	if err != nil || n != 1 || lcExists(name) {
		t.Fatalf("second pass: n %d err %v; want the dead worker's orphan removed", n, err)
	}
}

// TestDocker_Lifecycle_UnmanagedUntouched: an expired, running container of this worker ID without
// io.minicloud.managed=1 survives both reapers, while the same container with the label (positive
// control) is removed by each in the same pass.
func TestDocker_Lifecycle_UnmanagedUntouched(t *testing.T) {
	noLeftAtEnd(t)
	task := lcTask(t, lcWorkerID, "", "")
	unmanaged, managed := "mc-"+lcName("lc-unmanaged"), "mc-"+lcName("lc-managed")
	lcOrphan(t, unmanaged, lcWorkerID, "0", false)
	lcOrphan(t, managed, lcWorkerID, "0", true)
	time.Sleep(1500 * time.Millisecond) // both past StartedAt + 0 + 2 x 500 ms
	n, err := task.ReapExpired(context.Background(), 500*time.Millisecond)
	t.Logf("deadline reaper: removed %d, err %v; unmanaged exists %v", n, err, lcExists(unmanaged))
	if err != nil || n != 1 || lcExists(managed) || !lcRunning(unmanaged) {
		t.Fatalf("deadline reaper: n %d err %v; want only the managed container removed", n, err)
	}
	lcOrphan(t, managed, lcWorkerID, "0", true)
	n, err = task.ReapStartup(context.Background())
	t.Logf("startup reaper: removed %d, err %v; unmanaged exists %v", n, err, lcExists(unmanaged))
	if err != nil || n != 1 || lcExists(managed) || !lcRunning(unmanaged) {
		t.Fatalf("startup reaper: n %d err %v; want only the managed container removed", n, err)
	}
}

// TestDocker_Lifecycle_DaemonUnreachable: with DOCKER_HOST at a socket that does not exist the
// self-check fails and container is not advertised; the same worker on the real socket advertises it.
func TestDocker_Lifecycle_DaemonUnreachable(t *testing.T) {
	noLeftAtEnd(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	host := fmt.Sprintf("unix:///run/user/%d/minicloud-no-such-%s.sock", os.Getuid(), lcRun)
	bad := lcTask(t, lcWorkerID, "", host)
	if err := bad.SelfCheck(ctx, true); err == nil || !strings.Contains(err.Error(), "docker version") {
		t.Fatalf("self-check on %s: %v, want the docker version failure", host, err)
	} else {
		t.Logf("self-check on %s: %v", host, err)
	}
	if got := container.AdvertisedTasks(ctx, bad, []string{"echo"}, true); len(got) != 1 || got[0] != "echo" {
		t.Fatalf("advertised %v with the daemon unreachable, want only echo", got)
	}
	if got := container.AdvertisedTasks(ctx, lcTask(t, lcWorkerID, "", ""), []string{"echo"}, true); len(got) != 2 {
		t.Fatalf("positive control: advertised %v on the real daemon, want echo and container", got)
	}
}

// dropFlagDocker writes a docker wrapper that removes "--cap-drop ALL" from every call and logs each
// subcommand to <dir>/calls.
func dropFlagDocker(t *testing.T) (path, calls string) {
	t.Helper()
	dir := t.TempDir()
	path, calls = filepath.Join(dir, "docker"), filepath.Join(dir, "calls")
	script := `#!/bin/bash
a=(); skip=0
for x in "$@"; do
  if [ "$skip" = 1 ]; then skip=0; continue; fi
  if [ "$x" = --cap-drop ]; then skip=1; continue; fi
  a+=("$x")
done
echo "${a[2]}" >> ` + calls + `
exec /usr/bin/docker "${a[@]}"
`
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path, calls
}

// TestDocker_Lifecycle_VerifyMismatch: a docker binary that drops --cap-drop ALL makes the first job
// decline container_unavailable after its create (the container is removed), and the second decline
// without any docker call; after a restart (a new task, the real binary) the same job runs.
func TestDocker_Lifecycle_VerifyMismatch(t *testing.T) {
	noLeftAtEnd(t)
	path, calls := dropFlagDocker(t)
	r := newLCRig(t, lcTask(t, lcWorkerID, path, ""), 1)
	first, second := lcAsg(lcName("lc-mis1"), 60, "id", "-u"), lcAsg(lcName("lc-mis2"), 60, "id", "-u")
	lcWaitDone(t, r.runAsync(t, context.Background(), first), time.Minute)
	raw, _ := os.ReadFile(calls)
	callsFirst := string(raw)
	lcWaitDone(t, r.runAsync(t, context.Background(), second), time.Minute)
	raw, _ = os.ReadFile(calls)
	results, declines, _ := r.coord.snapshot()
	t.Logf("docker calls of the first job %q, of both %q; results %v; declines %v", callsFirst, string(raw), results, declines)
	if !strings.Contains(callsFirst, "create\n") || string(raw) != callsFirst {
		t.Fatalf("want a create in the first job and no docker call in the second")
	}
	if len(results) != 0 || len(declines) != 2 {
		t.Fatalf("want two declines and no result")
	}
	for _, d := range declines {
		if d["reason"] != string(domain.DeclineContainerUnavailable) {
			t.Fatalf("decline reason %v, want %s", d["reason"], domain.DeclineContainerUnavailable)
		}
	}
	if lcExists("mc-"+first.AttemptID) || lcExists("mc-"+second.AttemptID) {
		t.Fatal("a container of the declined jobs exists")
	}

	restarted := newLCRig(t, lcTask(t, lcWorkerID, "", ""), 1)
	lcWaitDone(t, restarted.runAsync(t, context.Background(), lcAsg(lcName("lc-mis3"), 60, "id", "-u")), time.Minute)
	results, declines, _ = restarted.coord.snapshot()
	if len(results) != 1 || results[0]["output"] != "65534\n" || len(declines) != 0 {
		t.Fatalf("positive control after restart: results %v declines %v, want output 65534", results, declines)
	}
}

// TestDocker_Lifecycle_CommandNotFound: a command missing from the image is reported 127 PERMANENT.
func TestDocker_Lifecycle_CommandNotFound(t *testing.T) {
	r := newLCRig(t, lcTask(t, lcWorkerID, "", ""), 1)
	noLeftAtEnd(t)
	a := lcAsg(lcName("lc-notfound"), 60, "/nonexistent")
	lcWaitDone(t, r.runAsync(t, context.Background(), a), time.Minute)
	results, declines, _ := r.coord.snapshot()
	t.Logf("results %v declines %v", results, declines)
	if len(results) != 1 || results[0]["exit_code"] != float64(127) || results[0]["error_classification"] != string(domain.ClassPermanent) {
		t.Fatalf("want one 127 PERMANENT result")
	}
	if lcExists("mc-" + a.AttemptID) {
		t.Fatal("container still exists")
	}
}

// logDocker writes a docker wrapper that logs each subcommand to <dir>/calls and runs the real binary.
func logDocker(t *testing.T) (path, calls string) {
	t.Helper()
	dir := t.TempDir()
	path, calls = filepath.Join(dir, "docker"), filepath.Join(dir, "calls")
	script := "#!/bin/bash\necho \"$3\" >> " + calls + "\nexec /usr/bin/docker \"$@\"\n"
	if err := os.WriteFile(path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return path, calls
}

// TestDocker_Overhead_FinalCheck (V3-1f): through the real container task, a job whose memory_mb fits
// the probed memory only without container.ContainerOverheadMB declines memory with no docker call;
// with the overhead's room it runs in a real container.
func TestDocker_Overhead_FinalCheck(t *testing.T) {
	noLeftAtEnd(t)
	path, calls := logDocker(t)
	for _, c := range []struct {
		extraMB int64 // room above memory_mb (reserve 0)
		run     bool
	}{{container.ContainerOverheadMB - 1, false}, {container.ContainerOverheadMB, true}} {
		_ = os.Remove(calls)
		r := newLCRig(t, lcTask(t, lcWorkerID, path, ""), 1)
		a := lcAsg(lcName(fmt.Sprintf("ovh-%d", c.extraMB)), 60, "echo", "ok")
		worker.SetCheckProbeForTest(r.agent, &memProbe{avail: availMiB(*a.Requirements.MemoryMB + c.extraMB)})
		lcWaitDone(t, r.runAsync(t, context.Background(), a), time.Minute)
		raw, _ := os.ReadFile(calls)
		results, declines, _ := r.coord.snapshot()
		t.Logf("room memory_mb+%d MiB: docker calls %q; results %v; declines %v", c.extraMB, string(raw), results, declines)
		if c.run {
			if len(results) != 1 || results[0]["output"] != "ok\n" || len(declines) != 0 || !strings.Contains(string(raw), "create\n") {
				t.Fatal("want one result with output ok from a real container, no decline")
			}
		} else if len(raw) != 0 || len(results) != 0 || len(declines) != 1 || declines[0]["reason"] != string(domain.DeclineMemory) {
			t.Fatal("want one memory decline, no result and no docker call")
		}
		if lcExists("mc-" + a.AttemptID) {
			t.Fatal("container still exists")
		}
	}
}

// TestDocker_Lifecycle_CapabilityRefresh (ADR-0026 Sections 8a and 11, V3-3c2): DockerPath is a path in
// the test's own temp directory; the daemon is available throughout, only the agent's view changes.
// No file there: the startup check fails at item 2 and container is never advertised (control a,
// symlink=false). With a symlink to the real docker the next refresh advertises container; with a
// sleep attempt running and at least one refresh passed meanwhile, the symlink is removed: two
// refreshes later container is withdrawn and the running container is still there. The symlink is
// then restored (the attempt's own post-run docker calls use the same path), container is advertised
// again, and the attempt commits with exit 0. Control b (mutant: startup reaper on every refresh) removes the running
// container at that passing refresh, and the test fails.
func TestDocker_Lifecycle_CapabilityRefresh(t *testing.T) {
	const interval = 2 * time.Second
	const workerID = "w_v3_3c2"
	with := []string{"echo", "sleep", "sha256_loop", container.TaskName}
	regs := func(c *lcCoord) [][]string {
		c.mu.Lock()
		defer c.mu.Unlock()
		return append([][]string(nil), c.regs...)
	}
	for _, symlink := range []bool{false, true} {
		t.Run(fmt.Sprintf("symlink=%v", symlink), func(t *testing.T) {
			noLeftAtEnd(t)
			dockerPath := filepath.Join(t.TempDir(), "docker")
			task := lcTask(t, workerID, dockerPath, "")
			c := &lcCoord{}
			ts := httptest.NewServer(c)
			t.Cleanup(ts.Close)
			agent := worker.NewAgent(&config.WorkerConfig{WorkerID: workerID, CoordinatorURL: ts.URL, HeartbeatInterval: time.Hour,
				TotalSlots: 1, ContainerRecheckInterval: interval}, executor.NewRegistry())
			worker.SetCheckProbeForTest(agent, platform.NewProbe(t.TempDir()))
			ctx, cancel := context.WithCancel(context.Background())
			wait := worker.StartContainerForTest(ctx, agent, task, nil)
			t.Cleanup(func() { cancel(); wait() })

			if !symlink {
				time.Sleep(3 * interval)
				if got := regs(c); len(got) != 0 {
					t.Fatalf("control a: no docker binary, yet registrations %v", got)
				}
				t.Logf("control a: no registration after 3 refresh intervals")
				return
			}
			if err := os.Symlink("/usr/bin/docker", dockerPath); err != nil {
				t.Fatal(err)
			}
			lcWaitUntil(t, "container advertised", time.Minute, func() bool { return len(regs(c)) == 1 })
			if got := regs(c)[0]; !slices.Equal(got, with) {
				t.Fatalf("first registration %v, want %v", got, with)
			}
			r := &lcRig{coord: c, agent: agent, task: task}
			a := lcAsg(lcName("lc-refresh"), 120, "sleep", "30")
			done := r.runAsync(t, ctx, a)
			lcWaitUntil(t, "the container running", time.Minute, func() bool { return lcRunning("mc-" + a.AttemptID) })
			time.Sleep(2 * interval) // at least one passing refresh while the attempt runs
			if err := os.Remove(dockerPath); err != nil {
				t.Fatal(err)
			}
			lcWaitUntil(t, "container withdrawn", time.Minute, func() bool { return len(regs(c)) >= 2 })
			got := regs(c)
			t.Logf("registrations %v; attempt container running at withdrawal: %v", got, lcRunning("mc-"+a.AttemptID))
			if len(got) != 2 || slices.Contains(got[1], container.TaskName) {
				t.Fatalf("registrations %v, want add then withdraw", got)
			}
			if !lcRunning("mc-" + a.AttemptID) {
				t.Fatal("the refresh removed the running attempt's container")
			}
			// The attempt's own post-run docker calls use the same DockerPath: restore it before the
			// sleep ends. The next refresh then advertises container again.
			if err := os.Symlink("/usr/bin/docker", dockerPath); err != nil {
				t.Fatal(err)
			}
			lcWaitUntil(t, "container advertised again", time.Minute, func() bool { return len(regs(c)) == 3 })
			if got := regs(c)[2]; !slices.Equal(got, with) {
				t.Fatalf("third registration %v, want %v", got, with)
			}
			lcWaitDone(t, done, time.Minute)
			results, declines, _ := c.snapshot()
			t.Logf("results %v, declines %v", results, declines)
			if len(results) != 1 || len(declines) != 0 || results[0]["error"] != "" || results[0]["exit_code"] != float64(0) {
				t.Fatalf("want one clean result (exit 0), got results %v declines %v", results, declines)
			}
		})
	}
}
