//go:build docker

package container

// Real-Docker tests (ADR-0024 Section 11.1). Run only as mcworker through the T1 wrapper, with
// make test-docker (Makefile), which builds this binary and runs it as
//
//	sudo -n -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v -test.run=^TestDocker_ < container.test
//
// The wrapper sets DOCKER_HOST to mcworker's rootless socket. TestMain picks a random run label;
// every container carries io.minicloud.managed=1 and io.minicloud.test_run=<that label>, and its name
// contains the label, so two runs at once never share a container name. Config.TestRun restricts the
// reapers to the label. After the tests TestMain asserts that no container with the label remains.
// Docker unreachable or the image missing is a FAIL with what to do, never a SKIP.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

const testRunLabel = LabelTestRun

// dockerTestImage is the pinned test image; make test-docker DOCKER_TEST_IMAGE=... overrides it
// with -ldflags -X (used to show the missing-image FAIL).
var dockerTestImage = testImage

// debianImage is debian:stable-slim, pinned: it has a setuid-root /bin/su (ADR-0024 Section 11.2
// privilege row), which busybox lacks. Allowlisted by these tests only; the owner pre-pulled it.
const debianImage = "debian@sha256:a64d9dbf633e2a2503afac76be521dc25d9b5765150b30d31a3914d4ae969cab"

// testRun is this run's io.minicloud.test_run value, set by TestMain.
var testRun string

func init() { runTests = dockerMain }

// newRunLabel is "run-" and 16 random hex digits: 20 characters of [a-z0-9-], valid for Config.TestRun.
func newRunLabel() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return "run-" + hex.EncodeToString(b[:])
}

// nm is a container or attempt name unique to this run.
func nm(s string) string { return testRun + "-" + s }

// dockerMain is TestMain for the docker build: preflight, the tests, then the end check.
func dockerMain(m *testing.M) int {
	testRun = newRunLabel()
	cfgDir, err := os.MkdirTemp("", "mc-docker-cfg-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL: preflight:", err)
		return 1
	}
	defer os.RemoveAll(cfgDir)
	task, err := newRealTask(cfgDir)
	if err == nil {
		err = preflight(task)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "FAIL: preflight:", err)
		return 1
	}
	fmt.Printf("test run label %s=%s, image %s\n", LabelTestRun, testRun, dockerTestImage)
	code := m.Run()
	if err := endCheck(task, testRun); err != nil {
		fmt.Fprintln(os.Stderr, "FAIL: end check:", err)
		return 1
	}
	fmt.Printf("end check: no container with label %s=%s remains\n", LabelTestRun, testRun)
	return code
}

func newRealTask(cfgDir string) (*Task, error) {
	host := os.Getenv("DOCKER_HOST")
	if !strings.HasPrefix(host, "unix:///run/user/") {
		return nil, fmt.Errorf("DOCKER_HOST=%q: run through make test-docker (the mcworker T1 wrapper)", host)
	}
	return &Task{Config: Config{
		AllowedImages: []string{dockerTestImage, debianImage},
		DockerPath:    "/usr/bin/docker",
		DockerHost:    host,
		ConfigDir:     cfgDir,
		WorkerID:      "w_v3_1d",
		TestRun:       testRun,
	}}, nil
}

// preflight fails when the daemon is unreachable or the pinned image is not in the mcworker daemon.
func preflight(task *Task) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if out, err := task.dockerOut(ctx, "version", "--format", "{{.Server.Version}}"); err != nil {
		return fmt.Errorf("docker daemon at %s unreachable: %v %s", task.Config.DockerHost, err, out)
	}
	if _, err := task.dockerOut(ctx, "image", "inspect", "--format", "{{.Id}}", dockerTestImage); err != nil {
		return fmt.Errorf("image %s is not in the mcworker daemon (tests never pull). Run as mcworker "+
			"(docs/runbooks/mcworker-rootless-docker.md Step 6):\n  DOCKER_HOST=\"unix:///run/user/$(id -u)/docker.sock\" docker pull %s",
			dockerTestImage, dockerTestImage)
	}
	if _, err := task.dockerOut(ctx, "image", "inspect", "--format", "{{.Id}}", debianImage); err != nil {
		return fmt.Errorf("image %s is not in the mcworker daemon (tests never pull). Pull it as the owner with:\n"+
			"  sudo -u mcworker env HOME=/home/mcworker DOCKER_HOST=unix:///run/user/997/docker.sock docker pull %s\n"+
			"(sudo -iu drops empty arguments, so use sudo -u with HOME)", debianImage, debianImage)
	}
	return nil
}

// endCheck fails when any container with io.minicloud.test_run=<run> exists. It looks at nothing else.
func endCheck(task *Task, run string) error {
	out, err := task.dockerOut(context.Background(), "ps", "--all", "--filter", "label="+LabelTestRun+"="+run, "--format", "{{.Names}}")
	if err != nil {
		return fmt.Errorf("docker ps: %w", err)
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		return fmt.Errorf("containers left with %s=%s: %q", LabelTestRun, run, s)
	}
	return nil
}

// realTask is a Task on the real daemon with this run's label.
func realTask(t *testing.T) *Task {
	t.Helper()
	task, err := newRealTask(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func realSpec(name string, cmd []string) spec {
	return spec{
		name:    name,
		labels:  [][2]string{{LabelManaged, "1"}, {testRunLabel, testRun}, {LabelAttemptID, name}},
		image:   dockerTestImage,
		command: cmd,
		lim:     ResolvedLimits{MemoryMB: 32, CPUsMilli: 500, PIDs: 64, TmpfsMB: 16},
	}
}

func assertNoLeftover(t *testing.T, task *Task) {
	t.Helper()
	if err := endCheck(task, testRun); err != nil {
		t.Fatal(err)
	}
}

// TestDocker_RunnerEndToEnd runs the runner's Section 7.2 steps 2 to 7 (Execute minus payload
// decoding, which the fake tests cover) so the container can carry the test_run label.
func TestDocker_RunnerEndToEnd(t *testing.T) {
	task := realTask(t)
	cases := []struct {
		name     string
		cmd      []string
		out      string
		code     int
		class    domain.ErrorClass
		msgStart string
	}{
		{"id", []string{"id"}, "uid=65534(nobody) gid=65534(nobody) groups=65534(nobody)\n", 0, "", ""},
		{"exit3", []string{"sh", "-c", "echo before; exit 3"}, "before\n", 3, domain.ClassUnknown, "exit 3: "},
		{"missing", []string{"/nonexistent"}, "", 127, domain.ClassPermanent, "exit 127: [FATAL tini"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if _, err := task.dockerOut(ctx, "image", "inspect", "--format", "{{.Id}}", dockerTestImage); err != nil {
				t.Fatalf("image inspect: %v (image must be pre-pulled into the mcworker daemon)", err)
			}
			s := realSpec("mc-"+nm(c.name), c.cmd)
			task.remove(s.name)
			defer func() { task.remove(s.name); assertNoLeftover(t, task) }()
			if err := task.createAndVerify(ctx, s); err != nil {
				t.Fatalf("createAndVerify: %v", err)
			}
			stdout, stderrTail, _ := task.startAttached(ctx, s.name)
			state, err := task.inspect(ctx, s.name)
			if err != nil {
				t.Fatalf("inspect after run: %v", err)
			}
			t.Logf("stdout %q stderr %q AppArmorProfile %q", stdout, stderrTail, state["AppArmorProfile"])
			out, err := mapExit(state, c.cmd[0], stdout, stderrTail)
			if out != c.out {
				t.Fatalf("output %q, want %q", out, c.out)
			}
			if c.code == 0 {
				if err != nil {
					t.Fatalf("mapExit error %v, want nil", err)
				}
				return
			}
			var ee *executor.ExitError
			if !errors.As(err, &ee) || ee.Code != c.code || ee.Class != c.class || !strings.HasPrefix(ee.Msg, c.msgStart) {
				t.Fatalf("mapExit error %#v, want code %d class %s msg %q...", err, c.code, c.class, c.msgStart)
			}
		})
	}
}

// TestDocker_VerifyCatchesMissingFlag: a container created without --cap-drop ALL is reported as
// exactly that mismatch on real inspect JSON (positive control: the full flag set passes above).
func TestDocker_VerifyCatchesMissingFlag(t *testing.T) {
	task := realTask(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s := realSpec("mc-"+nm("nocapdrop"), []string{"id"})
	args := createArgs(s)
	i := slices.Index(args, "--cap-drop")
	if i < 0 || args[i+1] != "ALL" {
		t.Fatalf("createArgs has no --cap-drop ALL: %q", args)
	}
	args = slices.Delete(args, i, i+2)
	task.remove(s.name)
	defer func() { task.remove(s.name); assertNoLeftover(t, task) }()
	if out, err := task.dockerOut(ctx, args...); err != nil {
		t.Fatalf("docker create: %v %s", err, out)
	}
	c, err := task.inspect(ctx, s.name)
	if err != nil {
		t.Fatal(err)
	}
	if bad := verifyMismatches(c, s); !slices.Equal(bad, []string{"HostConfig.CapDrop"}) {
		t.Fatalf("mismatches %v, want [HostConfig.CapDrop]", bad)
	}
	_, hasMounts := field(c, "HostConfig", "Mounts")
	t.Logf("HostConfig.Mounts present: %v", hasMounts)
}

// dockerChildren lists the processes whose parent is this test process (Section 7.4: no docker
// child of an attempt outlives Execute).
func dockerChildren(t *testing.T) []string {
	t.Helper()
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	var out []string
	for _, p := range stats {
		raw, err := os.ReadFile(p)
		if err != nil {
			continue // exited meanwhile
		}
		s := string(raw)
		i := strings.LastIndexByte(s, ')')
		f := strings.Fields(s[i+1:]) // state, ppid, ...
		if len(f) > 1 && f[1] == strconv.Itoa(os.Getpid()) {
			out = append(out, s[:i+1])
		}
	}
	return out
}

func assertNoChildren(t *testing.T) {
	t.Helper()
	if c := dockerChildren(t); len(c) != 0 {
		t.Fatalf("child processes left: %v", c)
	}
}

// captureLog sends slog output to a buffer as well as stderr for the rest of the test.
func captureLog(t *testing.T) *bytes.Buffer {
	buf := &bytes.Buffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.MultiWriter(buf, os.Stderr), nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

func realRunCtx(ctx context.Context, attempt string) context.Context {
	return executor.WithAttempt(executor.WithMemoryMB(ctx, 64),
		executor.AttemptInfo{JobID: "job_v3_1d", AttemptID: attempt, TimeoutSeconds: 2})
}

func realPayload(cmd ...string) []byte {
	raw, _ := json.Marshal(map[string]any{"image": dockerTestImage, "command": cmd})
	return raw
}

func exists(task *Task, name string) bool {
	_, err := task.inspect(context.Background(), name)
	return err == nil
}

// TestDocker_StopOnTimeout: the real Execute of a sleep 300 job with a 2 s task timeout ends by the
// timeout (TRANSIENT), the stop path removes the container and no docker child remains.
func TestDocker_StopOnTimeout(t *testing.T) {
	task := realTask(t)
	logs := captureLog(t)
	defer assertNoLeftover(t, task)
	reg := executor.NewRegistry()
	reg.Register(task)
	start := time.Now()
	_, code, err := reg.Execute(realRunCtx(context.Background(), nm("timeout")), TaskName, realPayload("sleep", "300"), 2*time.Second)
	d := time.Since(start)
	t.Logf("Execute returned after %v: code %d err %v", d, code, err)
	if !errors.Is(err, domain.ErrTaskTimeout) || code != 1 || executor.Classify(err) != domain.ClassTransient {
		t.Fatalf("code %d err %v, want the timeout", code, err)
	}
	if d > 2*time.Second+DefaultStopBudget {
		t.Fatalf("took %v, past timeout + stop budget", d)
	}
	if exists(task, "mc-"+nm("timeout")) {
		t.Fatal("container still exists after the stop path")
	}
	if strings.Contains(logs.String(), "stop path step failed") {
		t.Fatalf("a stop step failed:\n%s", logs)
	}
	assertNoChildren(t)
}

// runCancelled runs Execute of cmd with grace 3 s, cancels it after 2 s and returns how long the
// stop path took after the cancel.
func runCancelled(t *testing.T, attempt string, cmd ...string) time.Duration {
	t.Helper()
	task := realTask(t)
	task.Config.StopGrace = 3 * time.Second
	logs := captureLog(t)
	defer assertNoLeftover(t, task)
	ctx, cancel := context.WithCancel(realRunCtx(context.Background(), attempt))
	defer cancel()
	const after = 2 * time.Second
	time.AfterFunc(after, cancel)
	start := time.Now()
	_, err := task.Execute(ctx, realPayload(cmd...))
	stopTook := time.Since(start) - after
	t.Logf("Execute returned %v after the cancel: err %v", stopTook, err)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
	if exists(task, "mc-"+attempt) {
		t.Fatal("container still exists after the stop path")
	}
	if strings.Contains(logs.String(), "stop path step failed") {
		t.Fatalf("a stop step failed (docker stop itself must succeed):\n%s", logs)
	}
	assertNoChildren(t)
	return stopTook
}

// TestDocker_StopOnCancel: cancellation of a sleep 300 job removes the container; sleep obeys
// SIGTERM, so docker stop returns well inside the 3 s grace (the control for the next test).
func TestDocker_StopOnCancel(t *testing.T) {
	if d := runCancelled(t, nm("cancel"), "sleep", "300"); d >= 3*time.Second {
		t.Fatalf("stop took %v, want under the 3 s grace for a program that obeys SIGTERM", d)
	}
}

// TestDocker_StopIgnoresSIGTERM: a program that ignores SIGTERM is killed by Docker after the
// grace: docker stop succeeds (no kill step) and takes at least the grace.
func TestDocker_StopIgnoresSIGTERM(t *testing.T) {
	d := runCancelled(t, nm("trap"), "sh", "-c", "trap '' TERM; sleep 300")
	if d < 3*time.Second || d > 3*time.Second+stopSlack {
		t.Fatalf("stop took %v, want between the 3 s grace and grace + 5 s", d)
	}
}

// createReal creates (and optionally starts) a container with the given labels.
func createReal(t *testing.T, task *Task, name string, labels [][2]string, startIt bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	s := realSpec(name, []string{"sleep", "300"})
	s.labels = labels
	task.remove(name)
	if err := task.createAndVerify(ctx, s); err != nil {
		t.Fatalf("create %s: %v", name, err)
	}
	if startIt {
		if out, err := task.dockerOut(ctx, "start", name); err != nil {
			t.Fatalf("start %s: %v %s", name, err, out)
		}
	}
}

// TestDocker_DeadlineReaper: a created-not-started container just created is kept; a started one
// with a tiny timeout label is kept inside its margin; both are removed once old enough.
func TestDocker_DeadlineReaper(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	created, started := "mc-"+nm("created"), "mc-"+nm("started")
	createReal(t, task, created, task.managedLabels([2]string{LabelWorkerID, task.Config.WorkerID}, [2]string{LabelTimeoutSeconds, "0"}), false)
	createReal(t, task, started, task.managedLabels([2]string{LabelWorkerID, task.Config.WorkerID}, [2]string{LabelTimeoutSeconds, "1"}), true)

	const lease = time.Second // margin 2 s
	n, err := task.ReapExpired(context.Background(), lease)
	if err != nil || n != 0 || !exists(task, created) || !exists(task, started) {
		t.Fatalf("first pass: n %d err %v; want both kept", n, err)
	}
	time.Sleep(3500 * time.Millisecond) // past Created + 0 + 2 s and StartedAt + 1 + 2 s
	n, err = task.ReapExpired(context.Background(), lease)
	t.Logf("second pass: removed %d, err %v", n, err)
	if err != nil || n != 2 || exists(task, created) || exists(task, started) {
		t.Fatalf("second pass: n %d err %v; want both removed", n, err)
	}
}

// TestDocker_StartupReaper: the startup reaper removes only containers with its own worker ID.
func TestDocker_StartupReaper(t *testing.T) {
	task := realTask(t)
	own, otherWorker := "mc-"+nm("own"), "mc-"+nm("other-worker")
	defer func() {
		task.remove(otherWorker)
		assertNoLeftover(t, task)
	}()
	createReal(t, task, own, task.managedLabels([2]string{LabelWorkerID, task.Config.WorkerID}), true)
	createReal(t, task, otherWorker, task.managedLabels([2]string{LabelWorkerID, task.Config.WorkerID + "_other"}), false)
	n, err := task.ReapStartup(context.Background())
	t.Logf("startup reaper: removed %d, err %v", n, err)
	if err != nil || n != 1 || exists(task, own) {
		t.Fatalf("n %d err %v; want own container removed", n, err)
	}
	if !exists(task, otherWorker) {
		t.Fatal("the startup reaper removed another worker's container")
	}
}

// TestDocker_OtherRunUntouched: a container of another test run (same worker ID, managed, expired,
// running) survives both reapers and this run's end check, while this run's own equal container is
// removed by each reaper (positive control) and the end check under the other label sees it.
func TestDocker_OtherRunUntouched(t *testing.T) {
	task := realTask(t)
	other := newRunLabel()
	foreign := "mc-" + other + "-foreign"
	labels := func(run string) [][2]string {
		return [][2]string{{LabelManaged, "1"}, {LabelTestRun, run}, {LabelWorkerID, task.Config.WorkerID}, {LabelTimeoutSeconds, "0"}}
	}
	t.Cleanup(func() {
		task.remove(foreign)
		if err := endCheck(task, other); err != nil {
			t.Errorf("cleanup of the other run's container: %v", err)
		}
	})
	createReal(t, task, foreign, labels(other), true)
	own := "mc-" + nm("own-expired")
	createReal(t, task, own, labels(testRun), true)

	time.Sleep(1500 * time.Millisecond) // both past StartedAt + 0 + 2 x 500 ms
	n, err := task.ReapExpired(context.Background(), 500*time.Millisecond)
	t.Logf("deadline reaper: removed %d, err %v; foreign exists %v", n, err, exists(task, foreign))
	if err != nil || n != 1 || exists(task, own) || !exists(task, foreign) {
		t.Fatalf("deadline reaper: n %d err %v; want only this run's container removed", n, err)
	}

	createReal(t, task, own, labels(testRun), true)
	n, err = task.ReapStartup(context.Background())
	t.Logf("startup reaper: removed %d, err %v; foreign exists %v", n, err, exists(task, foreign))
	if err != nil || n != 1 || exists(task, own) || !exists(task, foreign) {
		t.Fatalf("startup reaper: n %d err %v; want only this run's container removed", n, err)
	}

	if err := endCheck(task, testRun); err != nil {
		t.Fatalf("this run's end check: %v (it must not see the other run's container)", err)
	}
	err = endCheck(task, other)
	t.Logf("end check under the other run's label: %v", err)
	if err == nil || !strings.Contains(err.Error(), foreign) {
		t.Fatalf("end check under %s: %v, want it to list %s", other, err, foreign)
	}
	if !exists(task, foreign) {
		t.Fatal("the other run's container is gone")
	}
}

// TestDocker_SelfCheck runs Section 8.1 items 1 to 8 on the real daemon, the startup sweep (item 8)
// and the labelled canary (item 7) included.
func TestDocker_SelfCheck(t *testing.T) {
	task := realTask(t)
	defer assertNoLeftover(t, task)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := task.SelfCheck(ctx, true); err != nil {
		t.Fatalf("SelfCheck: %v", err)
	}
}
