//go:build docker

package container

// Real-Docker tests (ADR-0024 Section 11.1). Run only as mcworker through the T1 wrapper:
//
//	go test -c -tags docker -o container.test ./internal/executor/container/
//	sudo -u mcworker /usr/local/libexec/minicloud/mc-test-as-mcworker -test.v -test.run=Docker < container.test
//
// The wrapper sets DOCKER_HOST to mcworker's rootless socket. Every container has --network none and
// the labels io.minicloud.managed=1 and io.minicloud.test_run=v3-1-measure; each test ends by
// asserting that no container with that test_run label remains.

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

const testRunLabel = "io.minicloud.test_run"
const testRun = "v3-1-measure"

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
		WorkerID:      "w_v3_1_measure",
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
			s := realSpec("mc-v3-1-measure-"+c.name, c.cmd)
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
	s := realSpec("mc-v3-1-measure-nocapdrop", []string{"id"})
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
