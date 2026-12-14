//go:build docker

package container

// Real-Docker tests (ADR-0024 Section 11.1). Run only as mcworker through the T1 wrapper:
//
//	go test -c -tags docker -o container.test ./internal/executor/container/
//	sudo -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v -test.run=Docker < container.test
//
// The wrapper sets DOCKER_HOST to mcworker's rootless socket. Every container has --network none and
// the labels io.minicloud.managed=1 and io.minicloud.test_run=v3-1c; each test ends by asserting
// that no container with that test_run label remains. Config.TestRun restricts the reapers to that
// label, so they cannot touch any other container on the daemon.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
const testRun = "v3-1c"

// realTask is a Task on the real daemon. Docker absent or DOCKER_HOST unset is a FAIL, not a SKIP.
func realTask(t *testing.T) *Task {
	t.Helper()
	host := os.Getenv("DOCKER_HOST")
	if !strings.HasPrefix(host, "unix:///run/user/") {
		t.Fatalf("DOCKER_HOST=%q: run through the mcworker wrapper", host)
	}
	return &Task{Config: Config{
		AllowedImages: []string{testImage},
		DockerPath:    "/usr/bin/docker",
		DockerHost:    host,
		ConfigDir:     t.TempDir(),
		WorkerID:      "w_v3_1c",
		TestRun:       testRun,
	}}
}

func realSpec(name string, cmd []string) spec {
	return spec{
		name:    name,
		labels:  [][2]string{{LabelManaged, "1"}, {testRunLabel, testRun}, {LabelAttemptID, name}},
		image:   testImage,
		command: cmd,
		lim:     ResolvedLimits{MemoryMB: 32, CPUsMilli: 500, PIDs: 64, TmpfsMB: 16},
	}
}

func assertNoLeftover(t *testing.T, task *Task) {
	t.Helper()
	out, err := task.dockerOut(context.Background(), "ps", "-a", "--filter", "label="+testRunLabel+"="+testRun, "--format", "{{.Names}}")
	if err != nil || strings.TrimSpace(string(out)) != "" {
		t.Fatalf("leftover containers %q, err %v", out, err)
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
			if _, err := task.dockerOut(ctx, "image", "inspect", "--format", "{{.Id}}", testImage); err != nil {
				t.Fatalf("image inspect: %v (image must be pre-pulled into the mcworker daemon)", err)
			}
			s := realSpec("mc-v3-1c-"+c.name, c.cmd)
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
	s := realSpec("mc-v3-1c-nocapdrop", []string{"id"})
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
		executor.AttemptInfo{JobID: "job_v3_1c", AttemptID: attempt, TimeoutSeconds: 2})
}

func realPayload(cmd ...string) []byte {
	raw, _ := json.Marshal(map[string]any{"image": testImage, "command": cmd})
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
	_, code, err := reg.Execute(realRunCtx(context.Background(), "v3-1c-timeout"), TaskName, realPayload("sleep", "300"), 2*time.Second)
	d := time.Since(start)
	t.Logf("Execute returned after %v: code %d err %v", d, code, err)
	if !errors.Is(err, domain.ErrTaskTimeout) || code != 1 || executor.Classify(err) != domain.ClassTransient {
		t.Fatalf("code %d err %v, want the timeout", code, err)
	}
	if d > 2*time.Second+DefaultStopBudget {
		t.Fatalf("took %v, past timeout + stop budget", d)
	}
	if exists(task, "mc-v3-1c-timeout") {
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
	if d := runCancelled(t, "v3-1c-cancel", "sleep", "300"); d >= 3*time.Second {
		t.Fatalf("stop took %v, want under the 3 s grace for a program that obeys SIGTERM", d)
	}
}

// TestDocker_StopIgnoresSIGTERM: a program that ignores SIGTERM is killed by Docker after the
// grace: docker stop succeeds (no kill step) and takes at least the grace.
func TestDocker_StopIgnoresSIGTERM(t *testing.T) {
	d := runCancelled(t, "v3-1c-trap", "sh", "-c", "trap '' TERM; sleep 300")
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
// with a tiny timeout label is kept inside its margin; both are removed once old enough; a managed
// container of another test run, equally old, is never touched.
func TestDocker_DeadlineReaper(t *testing.T) {
	task := realTask(t)
	const other = "mc-v3-1c-other-run"
	defer func() {
		task.remove(other)
		assertNoLeftover(t, task)
	}()
	createReal(t, task, "mc-v3-1c-created", task.managedLabels([2]string{LabelWorkerID, "w_v3_1c"}, [2]string{LabelTimeoutSeconds, "0"}), false)
	createReal(t, task, "mc-v3-1c-started", task.managedLabels([2]string{LabelWorkerID, "w_v3_1c"}, [2]string{LabelTimeoutSeconds, "1"}), true)
	createReal(t, task, other, [][2]string{{LabelManaged, "1"}, {LabelTestRun, "v3-1c-other"}, {LabelTimeoutSeconds, "0"}}, false)

	const lease = time.Second // margin 2 s
	n, err := task.ReapExpired(context.Background(), lease)
	if err != nil || n != 0 || !exists(task, "mc-v3-1c-created") || !exists(task, "mc-v3-1c-started") {
		t.Fatalf("first pass: n %d err %v; want both kept", n, err)
	}
	time.Sleep(3500 * time.Millisecond) // past Created + 0 + 2 s and StartedAt + 1 + 2 s
	n, err = task.ReapExpired(context.Background(), lease)
	t.Logf("second pass: removed %d, err %v", n, err)
	if err != nil || n != 2 || exists(task, "mc-v3-1c-created") || exists(task, "mc-v3-1c-started") {
		t.Fatalf("second pass: n %d err %v; want both removed", n, err)
	}
	if !exists(task, other) {
		t.Fatal("the reaper removed a container of another test run")
	}
}

// TestDocker_StartupReaper: the startup reaper removes only containers with its own worker ID.
func TestDocker_StartupReaper(t *testing.T) {
	task := realTask(t)
	defer func() {
		task.remove("mc-v3-1c-other-worker")
		assertNoLeftover(t, task)
	}()
	createReal(t, task, "mc-v3-1c-own", task.managedLabels([2]string{LabelWorkerID, "w_v3_1c"}), true)
	createReal(t, task, "mc-v3-1c-other-worker", task.managedLabels([2]string{LabelWorkerID, "w_v3_1c_other"}), false)
	n, err := task.ReapStartup(context.Background())
	t.Logf("startup reaper: removed %d, err %v", n, err)
	if err != nil || n != 1 || exists(task, "mc-v3-1c-own") {
		t.Fatalf("n %d err %v; want own container removed", n, err)
	}
	if !exists(task, "mc-v3-1c-other-worker") {
		t.Fatal("the startup reaper removed another worker's container")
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

// TestDocker_ZZEndCheck lists every container with the test run label, and every managed one.
func TestDocker_ZZEndCheck(t *testing.T) {
	task := realTask(t)
	for _, f := range []string{"label=" + LabelTestRun + "=" + testRun, "label=" + LabelManaged + "=1"} {
		out, err := task.dockerOut(context.Background(), "ps", "-a", "--filter", f, "--format", "{{.Names}}")
		t.Logf("docker ps -a --filter %s: %q err %v", f, out, err)
		if err != nil || strings.TrimSpace(string(out)) != "" {
			t.Fatalf("containers left for %s: %q err %v", f, out, err)
		}
	}
}
