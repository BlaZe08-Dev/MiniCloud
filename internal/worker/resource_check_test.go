package worker_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/platform"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker/workertest"
)

// Tests of the final memory check and the decline (ADR-0023 Section 7.5, V2-3d2b).

const cMiB = int64(1 << 20)

// memProbe is a fake probe for the final check. hang, when set, blocks Telemetry until closed and
// ignores the context (a probe that hangs).
type memProbe struct {
	mu     sync.Mutex
	avail  *int64
	err    error
	panics bool
	hang   chan struct{}
	calls  int
}

func (p *memProbe) Hardware(context.Context) (domain.NodeHardware, error) {
	return domain.NodeHardware{OS: "linux", Arch: "amd64"}, nil
}

func (p *memProbe) Telemetry(context.Context) (domain.NodeTelemetry, error) {
	p.mu.Lock()
	p.calls++
	avail, err, panics, hang := p.avail, p.err, p.panics, p.hang
	p.mu.Unlock()
	if hang != nil {
		<-hang
	}
	if panics {
		panic("probe boom")
	}
	return domain.NodeTelemetry{MemoryAvailableBytes: avail}, err
}

func (p *memProbe) set(avail *int64) { p.mu.Lock(); p.avail = avail; p.mu.Unlock() }
func (p *memProbe) n() int           { p.mu.Lock(); defer p.mu.Unlock(); return p.calls }

func availMiB(m int64) *int64 { v := m * cMiB; return &v }

// spyTask counts executions. With release set it blocks until release closes or its context ends.
type spyTask struct {
	calls   atomic.Int64
	started chan string
	release chan struct{}
	fail    error
	panics  bool
	onRun   func()
}

func (s *spyTask) Name() string            { return "spy" }
func (s *spyTask) Validate(_ []byte) error { return nil }
func (s *spyTask) Execute(ctx context.Context, _ []byte) (string, error) {
	s.calls.Add(1)
	if s.onRun != nil {
		s.onRun()
	}
	if s.started != nil {
		s.started <- "started"
	}
	if s.release != nil {
		select {
		case <-s.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if s.panics {
		panic("task boom")
	}
	return "ok", s.fail
}

type creq struct {
	kind string // decline, result, renew, register, poll, heartbeat
	path string // escaped
	body map[string]any
}

// ccoord is a fake coordinator. Each handler gets the 1-based hit count of its kind and returns a
// status and an error code ("" for none); nil means 200 (204 for poll).
type ccoord struct {
	mu      sync.Mutex
	reqs    []creq
	hits    map[string]int
	decline func(n int) (int, string)
	renew   func(n int) (int, string)
	poll    func(n int) (int, string)
}

func (c *ccoord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(raw, &body)
	p := r.URL.EscapedPath()
	kind := p[strings.LastIndex(p, "/")+1:]
	c.mu.Lock()
	c.reqs = append(c.reqs, creq{kind, p, body})
	if c.hits == nil {
		c.hits = map[string]int{}
	}
	c.hits[kind]++
	n := c.hits[kind]
	h := map[string]func(int) (int, string){"decline": c.decline, "renew": c.renew, "poll": c.poll}[kind]
	c.mu.Unlock()
	status, code := 200, ""
	if kind == "poll" {
		status = http.StatusNoContent
	}
	if h != nil {
		status, code = h(n)
	}
	if kind == "poll" && status == 200 {
		_, _ = io.WriteString(w, code) // for poll, the "code" is the 200 body
		return
	}
	w.WriteHeader(status)
	switch {
	case code != "":
		_, _ = fmt.Fprintf(w, `{"error":{"code":%q,"message":"x"}}`, code)
	case kind == "renew" && status == 200:
		_, _ = io.WriteString(w, `{"status":"RENEWED","cancel_requested":false}`)
	}
}

func (c *ccoord) all() []creq { c.mu.Lock(); defer c.mu.Unlock(); return slices.Clone(c.reqs) }

func (c *ccoord) of(kind string) []creq {
	var out []creq
	for _, q := range c.all() {
		if q.kind == kind {
			out = append(out, q)
		}
	}
	return out
}

func (c *ccoord) count(kind string) int { return len(c.of(kind)) }

type crig struct {
	t     *testing.T
	coord *ccoord
	clk   *workertest.FakeClock
	spy   *spyTask
	agent *worker.Agent
}

// newCRig builds an agent with the fake coordinator, a spy task and probe as its check probe
// (nil: no probe, as with node reporting off). The receipt clock is the fake clock.
func newCRig(t *testing.T, probe platform.Probe, slots int) *crig {
	t.Helper()
	return newCRigTask(t, probe, slots, nil)
}

// newCRigTask is newCRig with the spy registered as wrap(spy) (nil: the spy itself).
func newCRigTask(t *testing.T, probe platform.Probe, slots int, wrap func(*spyTask) executor.Task) *crig {
	t.Helper()
	c := &ccoord{}
	ts := httptest.NewServer(c)
	t.Cleanup(ts.Close)
	clk := workertest.NewFakeClock(t0)
	spy := &spyTask{}
	reg := executor.NewRegistry()
	if wrap != nil {
		reg.Register(wrap(spy))
	} else {
		reg.Register(spy)
	}
	reg.Register(&executor.EchoTask{})
	a := worker.NewAgent(&config.WorkerConfig{WorkerID: "w1", CoordinatorURL: ts.URL, HeartbeatInterval: time.Hour, TotalSlots: slots}, reg)
	a.SetClock(clk)
	worker.SetNowForTest(a, clk.Now)
	worker.SetCheckProbeForTest(a, probe)
	return &crig{t: t, coord: c, clk: clk, spy: spy, agent: a}
}

var rcOK = &coordinator.ResourceCheck{MemoryReserveMB: 100, TelemetryIntervalMS: 10_000}

func dasg(id string, req *domain.Requirements, rc *coordinator.ResourceCheck) *coordinator.WorkAssignment {
	return &coordinator.WorkAssignment{JobID: "job-" + id, AttemptID: id, LeaseToken: "tok-" + id, TaskType: "spy",
		Payload: json.RawMessage(`{}`), TimeoutSeconds: 60, LeaseDurationSeconds: 30, Requirements: req, ResourceCheck: rc}
}

func mem(mb int64) *domain.Requirements { return &domain.Requirements{MemoryMB: &mb} }

// runAsync runs ExecuteAndReport in the background; the channel closes when it returns.
func (r *crig) runAsync(ctx context.Context, asg *coordinator.WorkAssignment) chan struct{} {
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.agent.ExecuteAndReport(ctx, asg)
	}()
	return done
}

// stepUntil advances the fake clock in small steps until done closes (bounded in real time).
func (r *crig) stepUntil(done chan struct{}, step time.Duration) {
	r.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for {
		select {
		case <-done:
			return
		default:
		}
		if time.Now().After(deadline) {
			r.t.Fatal("ExecuteAndReport did not return")
		}
		r.clk.Advance(step)
		time.Sleep(2 * time.Millisecond)
	}
}

func declineReasons(c *ccoord) []string {
	var out []string
	for _, q := range c.of("decline") {
		s, _ := q.body["reason"].(string)
		out = append(out, s)
	}
	return out
}

func TestWorker_Check_Decisions(t *testing.T) {
	big := int64(1) << 62
	osOnly := &domain.Requirements{OS: ptr("linux")}
	cases := []struct {
		name       string
		probe      *memProbe // nil: no check probe
		req        *domain.Requirements
		rc         *coordinator.ResourceCheck
		run        bool
		reason     string
		probeCalls int
	}{
		{"passes at exact fit", &memProbe{avail: availMiB(1000)}, mem(900), rcOK, true, "", 1},
		{"one MiB short declines memory", &memProbe{avail: availMiB(1000)}, mem(901), rcOK, false, "memory", 1},
		{"bytes round down", &memProbe{avail: ptrI(1000*cMiB - 1)}, mem(900), rcOK, false, "memory", 1},
		{"reserve is subtracted", &memProbe{avail: availMiB(1000)}, mem(900), &coordinator.ResourceCheck{MemoryReserveMB: 101, TelemetryIntervalMS: 10_000}, false, "memory", 1},
		{"nil available is probe_unknown", &memProbe{}, mem(1), rcOK, false, "probe_unknown", 1},
		{"probe error is probe_unknown", &memProbe{avail: availMiB(1000), err: errors.New("x")}, mem(1), rcOK, false, "probe_unknown", 1},
		{"probe panic is probe_unknown", &memProbe{avail: availMiB(1000), panics: true}, mem(1), rcOK, false, "probe_unknown", 1},
		{"no check probe is probe_unknown", nil, mem(1), rcOK, false, "probe_unknown", 0},
		{"memory_mb without resource_check", &memProbe{avail: availMiB(1000)}, mem(1), nil, false, "probe_unknown", 0},
		{"negative reserve", &memProbe{avail: availMiB(1000)}, mem(1), &coordinator.ResourceCheck{MemoryReserveMB: -1, TelemetryIntervalMS: 10_000}, false, "probe_unknown", 0},
		{"reserve 2^62", &memProbe{avail: ptrI(1 << 62)}, mem(1), &coordinator.ResourceCheck{MemoryReserveMB: big, TelemetryIntervalMS: 10_000}, false, "probe_unknown", 0},
		{"reserve -2^62 does not wrap into room", &memProbe{avail: availMiB(0)}, mem(1), &coordinator.ResourceCheck{MemoryReserveMB: -big, TelemetryIntervalMS: 10_000}, false, "probe_unknown", 0},
		{"interval 0", &memProbe{avail: availMiB(1000)}, mem(1), &coordinator.ResourceCheck{MemoryReserveMB: 0, TelemetryIntervalMS: 0}, false, "probe_unknown", 0},
		{"interval negative", &memProbe{avail: availMiB(1000)}, mem(1), &coordinator.ResourceCheck{MemoryReserveMB: 0, TelemetryIntervalMS: -1}, false, "probe_unknown", 0},
		{"interval above one hour", &memProbe{avail: availMiB(1000)}, mem(1), &coordinator.ResourceCheck{MemoryReserveMB: 0, TelemetryIntervalMS: 3_600_001}, false, "probe_unknown", 0},
		{"interval 2^62", &memProbe{avail: availMiB(1000)}, mem(1), &coordinator.ResourceCheck{MemoryReserveMB: 0, TelemetryIntervalMS: big}, false, "probe_unknown", 0},
		{"demand 0", &memProbe{avail: availMiB(1000)}, mem(0), rcOK, false, "probe_unknown", 0},
		{"demand negative", &memProbe{avail: availMiB(1000)}, mem(-5), rcOK, false, "probe_unknown", 0},
		{"no requirements: zero probe calls", &memProbe{avail: availMiB(0)}, nil, nil, true, "", 0},
		{"os only: zero probe calls", &memProbe{avail: availMiB(0)}, osOnly, rcOK, true, "", 0},
		{"no requirements, no probe", nil, nil, nil, true, "", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var p platform.Probe
			if c.probe != nil {
				p = c.probe
			}
			r := newCRig(t, p, 1)
			r.agent.ExecuteAndReport(context.Background(), dasg("att-1", c.req, c.rc))
			if got := r.spy.calls.Load() == 1; got != c.run {
				t.Fatalf("executor calls = %d, want run=%v", r.spy.calls.Load(), c.run)
			}
			if c.run {
				if r.coord.count("result") != 1 || r.coord.count("decline") != 0 {
					t.Fatalf("results %d declines %d, want 1 and 0", r.coord.count("result"), r.coord.count("decline"))
				}
			} else {
				if got := declineReasons(r.coord); !slices.Equal(got, []string{c.reason}) || r.coord.count("result") != 0 {
					t.Fatalf("declines %v results %d, want [%s] and 0", got, r.coord.count("result"), c.reason)
				}
			}
			if c.probe != nil && c.probe.n() != c.probeCalls {
				t.Fatalf("probe calls = %d, want %d", c.probe.n(), c.probeCalls)
			}
			if n := worker.CheckedForTest(r.agent); n != 0 {
				t.Fatalf("records after the attempt ended = %d", n)
			}
		})
	}
}

func ptr(s string) *string { return &s }
func ptrI(v int64) *int64  { return &v }

// TestWorker_Check_ProbeHangs: a probe that ignores its context is abandoned after 2 s
// (probe_unknown); while that call has not returned, the next check fails at once without a second
// call; once it returns, the probe is used again.
func TestWorker_Check_ProbeHangs(t *testing.T) {
	hang := make(chan struct{})
	p := &memProbe{avail: availMiB(1000), hang: hang}
	r := newCRig(t, p, 1)
	start := time.Now()
	r.agent.ExecuteAndReport(context.Background(), dasg("a1", mem(1), rcOK))
	if el := time.Since(start); el < 1900*time.Millisecond || el > 5*time.Second {
		t.Fatalf("hung probe call took %v, want about 2s", el)
	}
	r.agent.ExecuteAndReport(context.Background(), dasg("a2", mem(1), rcOK))
	if got := declineReasons(r.coord); !slices.Equal(got, []string{"probe_unknown", "probe_unknown"}) || p.n() != 1 {
		t.Fatalf("declines %v probe calls %d, want two probe_unknown and 1 call", got, p.n())
	}
	p.mu.Lock()
	p.hang = nil
	p.mu.Unlock()
	close(hang)
	waitFor(t, "the probe to be usable again", func() bool {
		r.agent.ExecuteAndReport(context.Background(), dasg(fmt.Sprintf("b%d", p.n()), mem(1), rcOK))
		return r.spy.calls.Load() == 1
	})
	if r.spy.calls.Load() != 1 {
		t.Fatal("job never ran")
	}
}

// TestWorker_Check_OwnRecent_TwoArrivingTogether: two attempts of 500 MiB on a two-slot worker with
// room for one (1000 - 100 reserve). The first to check passes and runs; the second sees its demand
// and declines memory. Run under -race -count=50.
func TestWorker_Check_OwnRecent_TwoArrivingTogether(t *testing.T) {
	r := newCRig(t, &memProbe{avail: availMiB(1000)}, 2)
	r.spy.release = make(chan struct{})
	r.spy.started = make(chan string, 2)
	ctx := context.Background()
	d1 := r.runAsync(ctx, dasg("a1", mem(500), rcOK))
	d2 := r.runAsync(ctx, dasg("a2", mem(500), rcOK))
	<-r.spy.started
	waitFor(t, "the decline", func() bool { return r.coord.count("decline") == 1 })
	select {
	case <-d1:
	case <-d2:
	case <-time.After(5 * time.Second):
		t.Fatal("the declined attempt did not return")
	}
	if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) || r.spy.calls.Load() != 1 || worker.CheckedForTest(r.agent) != 1 {
		t.Fatalf("declines %v, executions %d, records %d; want [memory], 1, 1", got, r.spy.calls.Load(), worker.CheckedForTest(r.agent))
	}
	close(r.spy.release)
	<-d1
	<-d2
	if n := worker.CheckedForTest(r.agent); n != 0 {
		t.Fatalf("records after both ended = %d", n)
	}
}

// TestWorker_Check_OwnRecent_Window: a passed attempt counts while its receipt is within one
// telemetry interval of the new receipt, and not after (it is then in the live sample).
func TestWorker_Check_OwnRecent_Window(t *testing.T) {
	r := newCRig(t, &memProbe{avail: availMiB(1000)}, 3)
	r.spy.release = make(chan struct{})
	r.spy.started = make(chan string, 3)
	ctx := context.Background()
	d1 := r.runAsync(ctx, dasg("a1", mem(500), rcOK))
	<-r.spy.started
	r.clk.Advance(10*time.Second - time.Millisecond)
	r.agent.ExecuteAndReport(ctx, dasg("a2", mem(500), rcOK)) // a1 still inside the window
	if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) {
		t.Fatalf("inside the window: declines %v, want [memory]", got)
	}
	r.clk.Advance(time.Millisecond) // a1's receipt is now exactly one interval old
	d3 := r.runAsync(ctx, dasg("a3", mem(500), rcOK))
	<-r.spy.started
	if r.coord.count("decline") != 1 || r.spy.calls.Load() != 2 {
		t.Fatalf("outside the window: declines %d executions %d, want 1 and 2", r.coord.count("decline"), r.spy.calls.Load())
	}
	close(r.spy.release)
	<-d1
	<-d3
}

// TestWorker_Check_OwnRecent_DeclinedRecordsNothing: a declined attempt adds no demand to the next.
func TestWorker_Check_OwnRecent_DeclinedRecordsNothing(t *testing.T) {
	p := &memProbe{avail: availMiB(500)}
	r := newCRig(t, p, 2)
	r.agent.ExecuteAndReport(context.Background(), dasg("a1", mem(500), rcOK)) // 500 - 100 < 500
	if worker.CheckedForTest(r.agent) != 0 {
		t.Fatal("a declined attempt was recorded")
	}
	p.set(availMiB(600)) // room for exactly one
	r.agent.ExecuteAndReport(context.Background(), dasg("a2", mem(500), rcOK))
	if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) || r.spy.calls.Load() != 1 {
		t.Fatalf("declines %v executions %d, want [memory] and 1", got, r.spy.calls.Load())
	}
}

// TestWorker_Check_OwnRecent_CurrentAttemptNotCountedTwice: the same attempt delivered again while
// it runs does not count its own demand against itself.
func TestWorker_Check_OwnRecent_CurrentAttemptNotCountedTwice(t *testing.T) {
	r := newCRig(t, &memProbe{avail: availMiB(600)}, 2) // room for one 500
	r.spy.release = make(chan struct{})
	r.spy.started = make(chan string, 2)
	ctx := context.Background()
	d1 := r.runAsync(ctx, dasg("a1", mem(500), rcOK))
	<-r.spy.started
	d2 := r.runAsync(ctx, dasg("a1", mem(500), rcOK))
	select {
	case <-r.spy.started:
	case <-d2:
		t.Fatalf("the redelivered attempt did not run; declines %v", declineReasons(r.coord))
	}
	close(r.spy.release)
	<-d1
	<-d2
}

// TestWorker_Check_RecordRemovedOnEveryExit: the record lives while the attempt runs and is gone
// after success, failure, panic and a lost lease.
func TestWorker_Check_RecordRemovedOnEveryExit(t *testing.T) {
	for _, exit := range []string{"success", "failure", "panic", "lost lease"} {
		t.Run(exit, func(t *testing.T) {
			r := newCRig(t, &memProbe{avail: availMiB(1000)}, 1)
			during := -1
			r.spy.onRun = func() { during = worker.CheckedForTest(r.agent) }
			switch exit {
			case "failure":
				r.spy.fail = errors.New("task failed")
			case "panic":
				r.spy.panics = true
			case "lost lease":
				r.spy.release = make(chan struct{})
				r.spy.started = make(chan string, 1)
				r.coord.renew = func(int) (int, string) { return http.StatusConflict, "LEASE_EXPIRED" }
			}
			asg := dasg("a1", mem(500), rcOK)
			done := make(chan struct{})
			go func() {
				defer close(done)
				defer func() { _ = recover() }()
				r.agent.ExecuteAndReport(context.Background(), asg)
			}()
			if exit == "lost lease" {
				<-r.spy.started
				r.stepUntil(done, time.Second)
				if r.coord.count("renew") == 0 || r.coord.count("result") != 0 {
					t.Fatalf("renews %d results %d", r.coord.count("renew"), r.coord.count("result"))
				}
			}
			<-done
			if during != 1 {
				t.Fatalf("records while running = %d, want 1", during)
			}
			if n := worker.CheckedForTest(r.agent); n != 0 {
				t.Fatalf("records after %s = %d, want 0", exit, n)
			}
		})
	}
}

// TestWorker_Decline_Delivery: the decline body, each final answer with exactly one request, and the
// three answers that turn into one TRANSIENT /result. The executor never runs.
func TestWorker_Decline_Delivery(t *testing.T) {
	const noEndpoint, rejected = "declined: coordinator has no decline endpoint", "declined: rejected by coordinator (HTTP 400)"
	cases := []struct {
		status   int
		code     string
		fallback string
	}{
		{200, "", ""},
		{409, "JOB_ALREADY_TERMINAL", ""},
		{409, "STALE_ATTEMPT_REJECTED", ""},
		{409, "LEASE_EXPIRED", ""},
		{409, "DECLINE_NOT_ALLOWED", ""},
		{403, "WORKER_MISMATCH", ""},
		{404, "JOB_NOT_FOUND", ""},
		{404, "ATTEMPT_NOT_FOUND", ""},
		{404, "WORKER_NOT_FOUND", ""},
		{404, "", noEndpoint},
		{404, "NOT_A_CODE_WE_KNOW", noEndpoint},
		{405, "", noEndpoint},
		{400, "INVALID_REQUEST", rejected},
		{400, "", rejected},
		// Any other 4xx except 408 and 429 is final (fix round 1, change A).
		{401, "", ""},
		{413, "", ""},
		{422, "UNPROCESSABLE", ""},
	}
	// Each id is path-escaped on its own (fix round 2, F-2): a slash, a space and a percent sign.
	ids := []struct{ job, att, path string }{
		{"job/1", "att/1", "/v1/jobs/job%2F1/attempts/att%2F1/decline"},
		{"job 1%", "att 1%", "/v1/jobs/job%201%25/attempts/att%201%25/decline"},
	}
	for _, c := range cases {
		for i, id := range ids {
			t.Run(fmt.Sprintf("%d_%s/ids%d", c.status, c.code, i), func(t *testing.T) {
				r := newCRig(t, nil, 1)
				r.coord.decline = func(int) (int, string) { return c.status, c.code }
				asg := dasg(id.att, mem(1), rcOK) // probe_unknown: no probe
				asg.JobID = id.job
				// Stepped, not synchronous: a retried final answer shows up as extra requests, not a hang.
				r.stepUntil(r.runAsync(context.Background(), asg), 50*time.Millisecond)
				ds := r.coord.of("decline")
				if len(ds) != 1 || r.spy.calls.Load() != 0 {
					t.Fatalf("declines %d executions %d, want 1 and 0", len(ds), r.spy.calls.Load())
				}
				if ds[0].path != id.path {
					t.Fatalf("decline path %q, want %q", ds[0].path, id.path)
				}
				want := map[string]any{"lease_token": "tok-" + id.att, "worker_id": "w1", "reason": "probe_unknown"}
				if fmt.Sprint(ds[0].body) != fmt.Sprint(want) {
					t.Fatalf("decline body %v, want %v", ds[0].body, want)
				}
				res := r.coord.of("result")
				if c.fallback == "" {
					if len(res) != 0 {
						t.Fatalf("results %d after a final decline answer, want 0", len(res))
					}
					return
				}
				if len(res) != 1 {
					t.Fatalf("results %d, want exactly 1", len(res))
				}
				b := res[0].body
				if b["error_classification"] != "TRANSIENT" || b["exit_code"] != float64(1) || b["output"] != "" || b["error"] != c.fallback || b["lease_token"] != "tok-"+id.att {
					t.Fatalf("fallback result body %v", b)
				}
			})
		}
	}
}

// TestWorker_Decline_RetriesWithBackoff: 503 then 200 retries once after a delivery backoff.
func TestWorker_Decline_RetriesWithBackoff(t *testing.T) {
	r := newCRig(t, nil, 1)
	r.coord.decline = func(n int) (int, string) {
		if n == 1 {
			return http.StatusServiceUnavailable, "SERVICE_UNAVAILABLE"
		}
		return 200, ""
	}
	r.stepUntil(r.runAsync(context.Background(), dasg("a1", mem(1), rcOK)), 50*time.Millisecond)
	if r.coord.count("decline") != 2 || r.coord.count("result") != 0 || r.spy.calls.Load() != 0 {
		t.Fatalf("declines %d results %d executions %d", r.coord.count("decline"), r.coord.count("result"), r.spy.calls.Load())
	}
	backoff := false
	for _, d := range r.clk.Requested() {
		if d >= worker.DeliveryBackoffBaseForTest/2 && d < worker.DeliveryBackoffBaseForTest {
			backoff = true
		}
	}
	if !backoff {
		t.Fatalf("no delivery backoff timer in %v", r.clk.Requested())
	}
}

// TestWorker_Decline_RetriedAnswers: 408, 429 and a 400 MALFORMED_JSON (a transit fault) are retried;
// the 200 that follows ends the decline with two requests, no /result and no execution.
func TestWorker_Decline_RetriedAnswers(t *testing.T) {
	cases := []struct {
		status int
		code   string
	}{{408, ""}, {429, ""}, {400, "MALFORMED_JSON"}}
	for _, c := range cases {
		t.Run(fmt.Sprintf("%d_%s", c.status, c.code), func(t *testing.T) {
			r := newCRig(t, nil, 1)
			r.coord.decline = func(n int) (int, string) {
				if n == 1 {
					return c.status, c.code
				}
				return 200, ""
			}
			r.stepUntil(r.runAsync(context.Background(), dasg("a1", mem(1), rcOK)), 50*time.Millisecond)
			if r.coord.count("decline") != 2 || r.coord.count("result") != 0 || r.spy.calls.Load() != 0 {
				t.Fatalf("declines %d results %d executions %d, want 2, 0, 0", r.coord.count("decline"), r.coord.count("result"), r.spy.calls.Load())
			}
		})
	}
}

// TestWorker_Decline_RenewalRunsWhileRetrying: the lease is renewed while a slow decline retries.
func TestWorker_Decline_RenewalRunsWhileRetrying(t *testing.T) {
	r := newCRig(t, nil, 1)
	r.coord.decline = func(int) (int, string) {
		if r.coord.count("renew") == 0 {
			return http.StatusTooManyRequests, ""
		}
		return 200, ""
	}
	r.stepUntil(r.runAsync(context.Background(), dasg("a1", mem(1), rcOK)), 500*time.Millisecond)
	if r.coord.count("renew") < 1 || r.coord.count("decline") < 2 || r.spy.calls.Load() != 0 {
		t.Fatalf("renews %d declines %d executions %d", r.coord.count("renew"), r.coord.count("decline"), r.spy.calls.Load())
	}
}

// TestWorker_Decline_BudgetExpiryStops: a decline that always fails stops at the delivery budget and
// sends nothing more.
func TestWorker_Decline_BudgetExpiryStops(t *testing.T) {
	r := newCRig(t, nil, 1)
	r.coord.decline = func(int) (int, string) { return http.StatusBadGateway, "" }
	start := r.clk.Now()
	r.stepUntil(r.runAsync(context.Background(), dasg("a1", mem(1), rcOK)), 500*time.Millisecond)
	if el := r.clk.Now().Sub(start); el < worker.ResultDeliveryBudget {
		t.Fatalf("gave up after %v of fake time, before the %v budget", el, worker.ResultDeliveryBudget)
	}
	n := r.coord.count("decline")
	r.clk.Advance(time.Hour)
	time.Sleep(20 * time.Millisecond)
	if r.coord.count("decline") != n || r.coord.count("result") != 0 || r.spy.calls.Load() != 0 {
		t.Fatalf("after the budget: declines %d (was %d) results %d executions %d", r.coord.count("decline"), n, r.coord.count("result"), r.spy.calls.Load())
	}
}

// TestWorker_Decline_LostLeaseSendsNothing: once a renewal says the lease is lost, the worker stops
// declining (and sends no result). The fake clock stops when the renewal arrives, so no backoff timer
// can fire again: at most the one decline already in flight may follow the renewal, the worker must
// return by itself, and nothing is sent after that. Run under -race -count=50.
func TestWorker_Decline_LostLeaseSendsNothing(t *testing.T) {
	r := newCRig(t, nil, 1)
	r.coord.decline = func(int) (int, string) { return http.StatusServiceUnavailable, "" }
	r.coord.renew = func(int) (int, string) { return http.StatusConflict, "LEASE_EXPIRED" }
	done := r.runAsync(context.Background(), dasg("a1", mem(1), rcOK))
	waitFor(t, "the renewal", func() bool {
		if r.coord.count("renew") > 0 {
			return true
		}
		r.clk.Advance(500 * time.Millisecond)
		time.Sleep(2 * time.Millisecond)
		return false
	})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatalf("the worker kept declining after the lease was lost: %d declines", r.coord.count("decline"))
	}
	reqs := r.coord.all()
	lost := slices.IndexFunc(reqs, func(q creq) bool { return q.kind == "renew" })
	after := 0
	for _, q := range reqs[lost+1:] {
		if q.kind == "decline" {
			after++
		}
	}
	time.Sleep(20 * time.Millisecond)
	if after > 1 || len(r.coord.all()) != len(reqs) || r.coord.count("result") != 0 || r.spy.calls.Load() != 0 {
		t.Fatalf("declines after the lost renewal %d (at most 1 in flight), requests %d then %d, results %d, executions %d",
			after, len(reqs), len(r.coord.all()), r.coord.count("result"), r.spy.calls.Load())
	}
}

// TestWorker_Decline_ShutdownStops: cancelling the worker mid-delivery ends it without more requests.
func TestWorker_Decline_ShutdownStops(t *testing.T) {
	r := newCRig(t, nil, 1)
	r.coord.decline = func(int) (int, string) { return http.StatusServiceUnavailable, "" }
	ctx, cancel := context.WithCancel(context.Background())
	done := r.runAsync(ctx, dasg("a1", mem(1), rcOK))
	waitFor(t, "the first decline", func() bool { return r.coord.count("decline") == 1 })
	cancel()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("delivery did not stop on shutdown")
	}
	r.clk.Advance(time.Hour)
	time.Sleep(20 * time.Millisecond)
	if r.coord.count("decline") != 1 || r.coord.count("result") != 0 {
		t.Fatalf("declines %d results %d after shutdown, want 1 and 0", r.coord.count("decline"), r.coord.count("result"))
	}
}

// TestWorker_Decline_FreesTheSlot: in the real work loop a declined attempt frees its slot: running
// goes back to 0 and the one-slot worker polls again.
func TestWorker_Decline_FreesTheSlot(t *testing.T) {
	r := newCRig(t, nil, 1)
	asg, _ := json.Marshal(map[string]any{"assignment": dasg("a1", mem(1), rcOK)})
	r.coord.poll = func(n int) (int, string) {
		if n == 1 {
			return 200, string(asg)
		}
		return http.StatusNoContent, ""
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.agent.Run(ctx) }()
	waitFor(t, "the decline and the next poll", func() bool {
		r.clk.Advance(worker.IdlePollInterval)
		return r.coord.count("decline") == 1 && r.coord.count("poll") >= 2
	})
	waitFor(t, "running back to 0", func() bool { return worker.RunningForTest(r.agent) == 0 })
	cancel()
	for {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			if r.spy.calls.Load() != 0 || r.coord.count("result") != 0 {
				t.Fatal("the declined job ran or reported a result")
			}
			return
		default:
			r.clk.Advance(time.Second)
			time.Sleep(time.Millisecond)
		}
	}
}

// TestWorker_Compat_V130CoordinatorEchoJob: against a coordinator of v1.3.0 (it ignores
// checks_resources and sends no requirements) the worker registers, polls and completes an echo job
// with no probe call and no decline.
func TestWorker_Compat_V130CoordinatorEchoJob(t *testing.T) {
	p := &memProbe{avail: availMiB(0)}
	r := newCRig(t, p, 1)
	asg := `{"assignment":{"job_id":"j1","attempt_id":"a1","attempt_no":1,"lease_token":"t","task_type":"echo","payload":{"message":"hi"},"timeout_seconds":60,"lease_duration_seconds":30}}`
	r.coord.poll = func(n int) (int, string) {
		if n == 1 {
			return 200, asg
		}
		return http.StatusNoContent, ""
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.agent.Run(ctx) }()
	waitFor(t, "the result", func() bool {
		r.clk.Advance(worker.IdlePollInterval)
		return r.coord.count("result") == 1
	})
	cancel()
	for stopped := false; !stopped; {
		select {
		case <-done:
			stopped = true
		default:
			r.clk.Advance(time.Second)
			time.Sleep(time.Millisecond)
		}
	}
	res := r.coord.of("result")[0].body
	if res["exit_code"] != float64(0) || !strings.Contains(fmt.Sprint(res["output"]), "hi") {
		t.Fatalf("result %v", res)
	}
	if r.coord.count("register") != 1 || r.coord.count("decline") != 0 || p.n() != 0 {
		t.Fatalf("registers %d declines %d probe calls %d, want 1, 0, 0", r.coord.count("register"), r.coord.count("decline"), p.n())
	}
}

func checksField(t *testing.T, body string) any {
	t.Helper()
	return ntField(t, body, "checks_resources")
}

// TestWorker_Register_ChecksResources_TrueWithNodeAndMemory: attached to a node whose probe reports
// available memory, the registration says checks_resources true.
func TestWorker_Register_ChecksResources_TrueWithNodeAndMemory(t *testing.T) {
	r := ntSetup(t, ntOn(ntDir(t), 0), nil)
	r.start()
	// Wait for the first poll: the registration reply has arrived, so stopping cannot cancel it.
	ntWaitFor(t, "a poll", func() bool { return r.polls() >= 1 })
	b := r.bodies(ntWorkReg)[0]
	if checksField(t, b) != true || ntField(t, b, "node_id") == nil {
		t.Fatalf("register body %s, want node_id and checks_resources true", b)
	}
}

// TestWorker_Register_ChecksResources_FalseCases: reporting off, a probe without available memory
// (as the fallback probe), a probe error, and a panicking probe all register false.
func TestWorker_Register_ChecksResources_FalseCases(t *testing.T) {
	cases := map[string]platform.Probe{
		"fallback probe (nil memory)": &memProbe{},
		"probe error":                 &memProbe{avail: availMiB(1000), err: errors.New("x")},
		"probe panic":                 &memProbe{avail: availMiB(1000), panics: true},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			r := ntSetup(t, ntOn(ntDir(t), 0), nil)
			worker.SetProbeFactoryForTest(r.agent, func(string) platform.Probe { return p })
			r.start()
			// Wait for the first poll: the registration reply has arrived, so stopping cannot cancel it.
			ntWaitFor(t, "a poll", func() bool { return r.polls() >= 1 })
			if b := r.bodies(ntWorkReg)[0]; checksField(t, b) != false || ntField(t, b, "node_id") == nil {
				t.Fatalf("register body %s, want node_id and checks_resources false", b)
			}
		})
	}
	t.Run("reporting off", func(t *testing.T) {
		r := ntSetup(t, ntCfg{}, nil)
		r.start()
		// Wait for the first poll: the registration reply has arrived, so stopping cannot cancel it.
		ntWaitFor(t, "a poll", func() bool { return r.polls() >= 1 })
		if b := r.bodies(ntWorkReg)[0]; checksField(t, b) != false {
			t.Fatalf("register body %s", b)
		}
	})
}

// TestWorker_Register_ChecksResources_FollowsAttachment: with a probe that reports memory, the value
// is true only while attached; after a detach it is false again.
func TestWorker_Register_ChecksResources_FollowsAttachment(t *testing.T) {
	r := ntSetup(t, ntCfg{}, nil)
	worker.SetCheckProbeForTest(r.agent, &memProbe{avail: availMiB(1000)})
	ctx := context.Background()
	steps := []struct {
		attach bool
		want   bool
	}{{false, false}, {true, true}, {false, false}}
	for i, s := range steps {
		if s.attach {
			worker.AttachNodeForTest(r.agent, "node-1")
		} else {
			worker.DetachNodeForTest(r.agent)
		}
		if err := worker.RegisterForTest(ctx, r.agent); err != nil {
			t.Fatal(err)
		}
		if b := r.bodies(ntWorkReg)[i]; checksField(t, b) != s.want {
			t.Fatalf("step %d: body %s, want checks_resources %v", i, b, s.want)
		}
	}
}

// TestWorker_Register_ChecksResources_D5SecondBodyFalse: when the coordinator rejects node_id (D5),
// the registration sent again without it says false; the re-attached one says true again.
func TestWorker_Register_ChecksResources_D5SecondBodyFalse(t *testing.T) {
	r := ntSetup(t, ntOn(ntDir(t), 0), func(path string, hit int, body string) ntReply {
		if path == "/v1/workers/register" && hit == 0 {
			return ntErr(400, "INVALID_REQUEST", nil)
		}
		return ntReply{}
	})
	r.start()
	r.waitCount(ntWorkReg, 3)
	b := r.bodies(ntWorkReg)
	if checksField(t, b[0]) != true || checksField(t, b[1]) != false || checksField(t, b[2]) != true {
		t.Fatalf("checks_resources in the three registrations: %q", b)
	}
}

// TestWorker_Register_ChecksResources_FalseLogsCause: attached to a node, every false registration
// logs one warning with exactly one cause and no raw error text; true and no node log none.
func TestWorker_Register_ChecksResources_FalseLogsCause(t *testing.T) {
	const msg = "registering with checks_resources=false"
	register := func(t *testing.T, r *ntRig, attach bool) {
		t.Helper()
		if attach {
			worker.AttachNodeForTest(r.agent, "node-1")
		} else {
			worker.DetachNodeForTest(r.agent)
		}
		if err := worker.RegisterForTest(context.Background(), r.agent); err != nil {
			t.Fatal(err)
		}
	}
	causes := func(logs string) []string {
		var out []string
		for _, line := range strings.Split(logs, "\n") {
			if strings.Contains(line, msg) {
				var e map[string]any
				_ = json.Unmarshal([]byte(line), &e)
				if e["worker_id"] != "w1" {
					t.Fatalf("log line without worker_id w1: %s", line)
				}
				out = append(out, fmt.Sprint(e["cause"]))
			}
		}
		return out
	}
	cases := []struct {
		name   string
		probe  platform.Probe
		attach bool
		want   []string
	}{
		{"probe_error", &memProbe{avail: availMiB(1000), err: errors.New("secret-probe-text")}, true, []string{"probe_error"}},
		{"memory_unknown", &memProbe{}, true, []string{"memory_unknown"}},
		{"probe_unavailable", nil, true, []string{"probe_unavailable"}},
		{"true logs none", &memProbe{avail: availMiB(1000)}, true, nil},
		{"no node logs none", &memProbe{}, false, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := ntSetup(t, ntCfg{}, nil)
			logs := r.logs
			worker.SetCheckProbeForTest(r.agent, c.probe)
			register(t, r, c.attach)
			if got := causes(logs.String()); !slices.Equal(got, c.want) || strings.Contains(logs.String(), "secret-probe-text") {
				t.Fatalf("causes %v, want %v; logs %s", got, c.want, logs.String())
			}
		})
	}
	t.Run("probe_busy", func(t *testing.T) {
		r := ntSetup(t, ntCfg{}, nil)
		logs := r.logs
		hang := make(chan struct{})
		t.Cleanup(func() { close(hang) })
		worker.SetCheckProbeForTest(r.agent, &memProbe{avail: availMiB(1000), hang: hang})
		register(t, r, true) // abandoned after the probe timeout: probe_error
		register(t, r, true) // that call has not returned: probe_busy
		if got := causes(logs.String()); !slices.Equal(got, []string{"probe_error", "probe_busy"}) {
			t.Fatalf("causes %v, want [probe_error probe_busy]; logs %s", got, logs.String())
		}
	})
}

// TestWorker_Check_BackToBackProbeNeverBusy (FLAKY-5): a call that has returned never leaves the
// next call seeing errProbeBusy, on the normal and the panic path. Run under -race.
func TestWorker_Check_BackToBackProbeNeverBusy(t *testing.T) {
	for _, panics := range []bool{false, true} {
		p := &memProbe{avail: availMiB(1000), panics: panics}
		r := newCRig(t, p, 1)
		for i := 0; i < 2000; i++ {
			if _, err := worker.SampleMemoryForTest(context.Background(), r.agent); errors.Is(err, worker.ErrProbeBusyForTest) {
				t.Fatalf("panics=%v call %d: %v", panics, i, err)
			}
		}
	}
}
