package worker_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker/workertest"
)

// Tests of the ADR-0024 Section 7.7 worker changes (V3-1b): a task's DeclineError is delivered as a
// decline, an ExitError's code and class reach /result, and memory_mb and the attempt identity reach
// the task. No Docker.

// ctxTask records what its context carried and returns ret.
type ctxTask struct {
	name    string
	ret     error
	waitCtx bool // block until the task context ends, then return ret
	started chan struct{}

	mu      sync.Mutex
	mb      int64
	hasMB   bool
	att     executor.AttemptInfo
	hasAtt  bool
	execute int
}

func (c *ctxTask) Name() string            { return c.name }
func (c *ctxTask) Validate(_ []byte) error { return nil }
func (c *ctxTask) Execute(ctx context.Context, _ []byte) (string, error) {
	c.mu.Lock()
	c.mb, c.hasMB = executor.MemoryMB(ctx)
	c.att, c.hasAtt = executor.Attempt(ctx)
	c.execute++
	c.mu.Unlock()
	if c.waitCtx {
		close(c.started)
		<-ctx.Done()
	}
	return "out", c.ret
}

// newTaskRig is newCRig with task registered too.
func newTaskRig(t *testing.T, probe platform.Probe, task executor.Task) *crig {
	t.Helper()
	c := &ccoord{}
	ts := httptest.NewServer(c)
	t.Cleanup(ts.Close)
	clk := workertest.NewFakeClock(t0)
	reg := executor.NewRegistry()
	reg.Register(task)
	a := worker.NewAgent(&config.WorkerConfig{WorkerID: "w1", CoordinatorURL: ts.URL, HeartbeatInterval: time.Hour, TotalSlots: 1}, reg)
	a.SetClock(clk)
	worker.SetNowForTest(a, clk.Now)
	worker.SetCheckProbeForTest(a, probe)
	return &crig{t: t, coord: c, clk: clk, spy: &spyTask{}, agent: a}
}

// TestWorker_TaskDecline_DeliversDecline: a task returning DeclineError makes ExecuteAndReport send
// the decline with its reason and never /result.
func TestWorker_TaskDecline_DeliversDecline(t *testing.T) {
	task := &ctxTask{name: "declines", ret: &executor.DeclineError{Reason: domain.DeclineContainerUnavailable}}
	r := newTaskRig(t, &memProbe{avail: availMiB(100_000)}, task)
	asg := dasg("a1", mem(64), rcOK)
	asg.TaskType = task.name
	r.agent.ExecuteAndReport(context.Background(), asg)
	if got := declineReasons(r.coord); !slices.Equal(got, []string{"container_unavailable"}) || r.coord.count("result") != 0 {
		t.Fatalf("declines %v results %d, want [container_unavailable] and 0", got, r.coord.count("result"))
	}
}

// TestWorker_TaskDecline_LostLeaseSendsNothing: when the lease is lost while the task runs, a
// DeclineError from the task sends neither a decline nor a result.
func TestWorker_TaskDecline_LostLeaseSendsNothing(t *testing.T) {
	task := &ctxTask{name: "declines", ret: &executor.DeclineError{Reason: domain.DeclineContainerUnavailable},
		waitCtx: true, started: make(chan struct{})}
	r := newTaskRig(t, &memProbe{avail: availMiB(100_000)}, task)
	r.coord.renew = func(int) (int, string) { return http.StatusConflict, "LEASE_EXPIRED" }
	asg := dasg("a1", mem(64), rcOK)
	asg.TaskType = task.name
	done := r.runAsync(context.Background(), asg)
	<-task.started
	r.stepUntil(done, time.Second)
	if r.coord.count("renew") == 0 || r.coord.count("decline") != 0 || r.coord.count("result") != 0 {
		t.Fatalf("renews %d declines %d results %d, want >0, 0, 0",
			r.coord.count("renew"), r.coord.count("decline"), r.coord.count("result"))
	}
}

// TestWorker_ExitError_ReachesResult: the ExitError's code and class are what /result carries.
func TestWorker_ExitError_ReachesResult(t *testing.T) {
	cases := []struct {
		name      string
		err       error
		wantCode  float64
		wantClass string
	}{
		{"code 3 permanent", &executor.ExitError{Code: 3, Class: domain.ClassPermanent, Msg: "exit 3: x"}, 3, "PERMANENT"},
		{"code 300 unknown", &executor.ExitError{Code: 300, Class: domain.ClassUnknown, Msg: "x"}, 1, "UNKNOWN"},
		{"lease_expired class", &executor.ExitError{Code: 5, Class: domain.ClassLeaseExpired, Msg: "x"}, 5, "UNKNOWN"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			task := &ctxTask{name: "exits", ret: c.err}
			r := newTaskRig(t, nil, task)
			asg := dasg("a1", nil, nil)
			asg.TaskType = task.name
			r.agent.ExecuteAndReport(context.Background(), asg)
			res := r.coord.of("result")
			if len(res) != 1 || r.coord.count("decline") != 0 {
				t.Fatalf("results %d declines %d, want 1 and 0", len(res), r.coord.count("decline"))
			}
			if res[0].body["exit_code"] != c.wantCode || res[0].body["error_classification"] != c.wantClass {
				t.Fatalf("result body %v, want exit_code %v class %s", res[0].body, c.wantCode, c.wantClass)
			}
		})
	}
}

// TestWorker_MemoryMBAndAttemptReachTask: requirements.memory_mb and the attempt identity reach the
// task through its context; without memory_mb, MemoryMB reports absent.
func TestWorker_MemoryMBAndAttemptReachTask(t *testing.T) {
	task := &ctxTask{name: "ctx"}
	r := newTaskRig(t, &memProbe{avail: availMiB(100_000)}, task)
	asg := dasg("a1", mem(64), rcOK)
	asg.TaskType = task.name
	r.agent.ExecuteAndReport(context.Background(), asg)
	task.mu.Lock()
	mb, hasMB, att, hasAtt := task.mb, task.hasMB, task.att, task.hasAtt
	task.mu.Unlock()
	want := executor.AttemptInfo{JobID: "job-a1", AttemptID: "a1", TimeoutSeconds: 60}
	if !hasMB || mb != 64 || !hasAtt || att != want {
		t.Fatalf("task saw memory %d/%v attempt %+v/%v, want 64/true %+v/true", mb, hasMB, att, hasAtt, want)
	}

	task2 := &ctxTask{name: "ctx"}
	r2 := newTaskRig(t, nil, task2)
	asg2 := dasg("a2", nil, nil)
	asg2.TaskType = task2.name
	r2.agent.ExecuteAndReport(context.Background(), asg2)
	task2.mu.Lock()
	defer task2.mu.Unlock()
	if task2.hasMB || task2.execute != 1 {
		t.Fatalf("without memory_mb the task saw MemoryMB present=%v (executions %d)", task2.hasMB, task2.execute)
	}
}
