package container

import (
	"context"
	"errors"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
)

// assertNoChildLeft: every docker process the fake recorded has exited and been reaped (Section 7.4:
// Execute never returns while a docker child of the attempt still runs).
func assertNoChildLeft(t *testing.T, f *fake) {
	t.Helper()
	for _, c := range f.calls() {
		if err := syscall.Kill(c.PID, 0); !errors.Is(err, syscall.ESRCH) {
			t.Fatalf("docker child %d (%q) still exists: kill(0) = %v", c.PID, c.Args, err)
		}
	}
}

func running(t *testing.T) string { return stateJSON(t, "running", 0, false, "") }
func exited(t *testing.T) string  { return stateJSON(t, "exited", 137, false, "") }

// TestStop_Steps: Section 7.4 steps 2 to 4, each step's success and failure.
func TestStop_Steps(t *testing.T) {
	cases := []struct {
		name    string
		sc      func(t *testing.T) map[string][]resp
		want    []string
		errHas  []string
		errNot  []string
		wantNil bool
	}{
		{"stop succeeds: no inspect, no kill",
			func(t *testing.T) map[string][]resp { return map[string][]resp{} },
			[]string{"stop", "rm"}, nil, nil, true},
		{"stop fails, inspect shows exited: kill skipped",
			func(t *testing.T) map[string][]resp {
				return map[string][]resp{"stop": {{Exit: 1}}, "inspect": {{Stdout: exited(t)}}}
			},
			[]string{"stop", "inspect", "rm"}, []string{"docker stop"}, []string{"docker kill", "docker rm"}, false},
		{"stop fails, inspect shows running: killed",
			func(t *testing.T) map[string][]resp {
				return map[string][]resp{"stop": {{Exit: 1}}, "inspect": {{Stdout: running(t)}}}
			},
			[]string{"stop", "inspect", "kill", "rm"}, []string{"docker stop"}, []string{"docker kill", "docker rm"}, false},
		{"stop fails, inspect fails: killed",
			func(t *testing.T) map[string][]resp {
				return map[string][]resp{"stop": {{Exit: 1}}, "inspect": {{Exit: 1}}}
			},
			[]string{"stop", "inspect", "kill", "rm"}, []string{"docker stop"}, []string{"docker kill"}, false},
		{"kill says is not running: success",
			func(t *testing.T) map[string][]resp {
				return map[string][]resp{"stop": {{Exit: 1}}, "inspect": {{Stdout: running(t)}},
					"kill": {{Exit: 1, Stderr: "Error response from daemon: cannot kill container: mc-x: container 0a1b is not running"}}}
			},
			[]string{"stop", "inspect", "kill", "rm"}, []string{"docker stop"}, []string{"docker kill"}, false},
		{"kill fails otherwise: reported, rm still runs",
			func(t *testing.T) map[string][]resp {
				return map[string][]resp{"stop": {{Exit: 1}}, "inspect": {{Stdout: running(t)}},
					"kill": {{Exit: 1, Stderr: "Cannot connect to the Docker daemon"}}}
			},
			[]string{"stop", "inspect", "kill", "rm"}, []string{"docker stop", "docker kill"}, []string{"docker rm"}, false},
		{"rm fails: reported",
			func(t *testing.T) map[string][]resp { return map[string][]resp{"rm": {{Exit: 1}}} },
			[]string{"stop", "rm"}, []string{"docker rm -f"}, []string{"docker stop", "docker kill"}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, c.sc(t))
			err := (&Task{Config: f.cfg}).stop(context.Background(), "mc-x")
			if got := f.keys(); !slices.Equal(got, c.want) {
				t.Fatalf("calls %v, want %v", got, c.want)
			}
			if c.wantNil != (err == nil) {
				t.Fatalf("err %v, want nil %v", err, c.wantNil)
			}
			for _, s := range c.errHas {
				if err == nil || !strings.Contains(err.Error(), s) {
					t.Fatalf("err %v, want it to name %q", err, s)
				}
			}
			for _, s := range c.errNot {
				if err != nil && strings.Contains(err.Error(), s) {
					t.Fatalf("err %v must not name %q", err, s)
				}
			}
			calls := f.calls()
			if a := calls[0].Args; !slices.Equal(a, []string{"stop", "--time", "5", "mc-x"}) {
				t.Fatalf("stop args %q, want the default grace of 5 s", a)
			}
			if a := calls[len(calls)-1].Args; !slices.Equal(a, []string{"rm", "-f", "mc-x"}) {
				t.Fatalf("last call %q, want rm -f", a)
			}
		})
	}
}

// TestStop_GraceRoundsUp: --time is whole seconds, rounded up from Config.StopGrace.
func TestStop_GraceRoundsUp(t *testing.T) {
	f := newFake(t, map[string][]resp{})
	cfg := f.cfg
	cfg.StopGrace = 1500 * time.Millisecond
	if err := (&Task{Config: cfg}).stop(context.Background(), "mc-x"); err != nil {
		t.Fatal(err)
	}
	if a := f.calls()[0].Args; !slices.Equal(a, []string{"stop", "--time", "2", "mc-x"}) {
		t.Fatalf("stop args %q, want --time 2", a)
	}
}

// TestStop_HungStopKilledAtGracePlus5: a docker stop that never returns is killed at grace + 5 s,
// then the container is inspected, killed and removed, and no child is left.
func TestStop_HungStopKilledAtGracePlus5(t *testing.T) {
	t.Parallel()
	f := newFake(t, map[string][]resp{"stop": {{SleepMS: 30_000}}, "inspect": {{Stdout: running(t)}}})
	cfg := f.cfg
	cfg.StopGrace = time.Second
	start := time.Now()
	err := (&Task{Config: cfg}).stop(context.Background(), "mc-x")
	d := time.Since(start)
	if d < 6*time.Second || d > 9*time.Second {
		t.Fatalf("stop path took %v, want the hung stop killed at grace + 5 s = 6 s", d)
	}
	if got := f.keys(); !slices.Equal(got, []string{"stop", "inspect", "kill", "rm"}) {
		t.Fatalf("calls %v", got)
	}
	if err == nil || !strings.Contains(err.Error(), "docker stop") {
		t.Fatalf("err %v, want the docker stop failure", err)
	}
	assertNoChildLeft(t, f)
}

// TestExecute_HungDaemonEndsAtBudget: every call after start hangs; Execute returns when the stop
// budget runs out, makes no call after it, and leaves no docker child.
func TestExecute_HungDaemonEndsAtBudget(t *testing.T) {
	t.Parallel()
	hang := resp{SleepMS: 30_000}
	f := newFake(t, map[string][]resp{
		"rm":      {{}, hang},
		"inspect": {{Stdout: inspectJSON(t, goodInspect(sampleLim, sampleCmd))}, hang},
		"start":   {hang}, "stop": {hang}, "kill": {hang},
	})
	cfg := f.cfg
	cfg.StopBudget = 1500 * time.Millisecond
	ctx, cancel := context.WithTimeout(runCtx(64), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := (&Task{Config: cfg}).Execute(ctx, []byte(samplePayload))
	d := time.Since(start)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err %v, want the job's deadline", err)
	}
	if d < 2*time.Second || d > 5*time.Second {
		t.Fatalf("Execute took %v, want about timeout 0.5 s + budget 1.5 s", d)
	}
	if got := f.keys(); !slices.Equal(got, []string{"image inspect", "rm", "create", "inspect", "start", "stop"}) {
		t.Fatalf("calls %v, want nothing after the budget ran out during stop", got)
	}
	assertNoChildLeft(t, f)
}

// TestExecute_CancelRunsStopPath: cancellation (also lease loss and shutdown) mid-run stops and
// removes the container and returns context.Canceled, never a result or a decline. The elapsed-time
// bound proves the cancel ends the attached start (Section 7.4 step 1) instead of waiting out the
// fake start's 10 s (F-V3-1c-audit-1).
func TestExecute_CancelRunsStopPath(t *testing.T) {
	f := newFake(t, happy(t, 0, resp{SleepMS: 10_000}))
	ctx, cancel := context.WithCancel(runCtx(64))
	time.AfterFunc(300*time.Millisecond, cancel)
	start := time.Now()
	_, err := (&Task{Config: f.cfg}).Execute(ctx, []byte(samplePayload))
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("Execute took %v after a cancel at 300 ms, want under 5 s", d)
	}
	if !errors.Is(err, context.Canceled) || isDecline(err) {
		t.Fatalf("err %v, want context.Canceled", err)
	}
	var ee *executor.ExitError
	if errors.As(err, &ee) {
		t.Fatalf("a cancelled run must not carry a result: %v", err)
	}
	if got := f.keys(); !slices.Equal(got, []string{"image inspect", "rm", "create", "inspect", "start", "stop", "rm"}) {
		t.Fatalf("calls %v", got)
	}
	assertNoChildLeft(t, f)
}

// TestExecute_TimeoutWinsOverStop: the registry still maps a run past its deadline to the timeout
// (TRANSIENT, exit 1) even when every stop step fails.
func TestExecute_TimeoutWinsOverStop(t *testing.T) {
	sc := happy(t, 0, resp{SleepMS: 10_000})
	sc["stop"] = []resp{{Exit: 1}}
	sc["kill"] = []resp{{Exit: 1}}
	sc["rm"] = []resp{{}, {Exit: 1}}
	sc["inspect"] = append(sc["inspect"][:1], resp{Exit: 1})
	f := newFake(t, sc)
	reg := executor.NewRegistry()
	reg.Register(&Task{Config: f.cfg})
	_, code, err := reg.Execute(runCtx(64), TaskName, []byte(samplePayload), 500*time.Millisecond)
	if !errors.Is(err, domain.ErrTaskTimeout) || code != 1 || executor.Classify(err) != domain.ClassTransient {
		t.Fatalf("code %d err %v, want the timeout", code, err)
	}
	if got := f.keys(); !slices.Equal(got, []string{"image inspect", "rm", "create", "inspect", "start", "stop", "inspect", "kill", "rm"}) {
		t.Fatalf("calls %v", got)
	}
}

// TestConfig_TestRunLabel: Config.TestRun is validated, and when set every created container carries
// io.minicloud.test_run right after the managed label.
func TestConfig_TestRunLabel(t *testing.T) {
	for _, bad := range []string{"V3", "a b", "x=y", strings.Repeat("a", 33), "a,label=x"} {
		f := newFake(t, happy(t, 0, resp{}))
		cfg := f.cfg
		cfg.TestRun = bad
		if _, err := (&Task{Config: cfg}).Execute(runCtx(64), []byte(samplePayload)); !isDecline(err) || len(f.calls()) != 0 {
			t.Fatalf("TestRun %q: err %v calls %v, want decline and no docker call", bad, err, f.keys())
		}
		if _, err := (&Task{Config: cfg}).ReapExpired(context.Background(), time.Minute); err == nil || len(f.calls()) != 0 {
			t.Fatalf("TestRun %q: reaper err %v calls %v, want refusal", bad, err, f.keys())
		}
	}
	f := newFake(t, happy(t, 0, resp{}))
	cfg := f.cfg
	cfg.TestRun = "v3-1c"
	if _, err := (&Task{Config: cfg}).Execute(runCtx(64), []byte(samplePayload)); err != nil {
		t.Fatal(err)
	}
	create := f.calls()[2].Args
	if !slices.Equal(create[:7], []string{"create", "--name", "mc-att_1", "--label", "io.minicloud.managed=1", "--label", "io.minicloud.test_run=v3-1c"}) {
		t.Fatalf("create args start %q", create[:7])
	}
}
