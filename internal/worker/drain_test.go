package worker_test

// Agent-side drain (ADR-0026 Section 7.3, V3-3c): the heartbeat's draining field stops polling,
// running attempts finish, "safe to stop" logs once nothing runs, and polling resumes on undrain.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

const (
	logDrained  = "worker drained by the coordinator; running attempts continue"
	logIdle     = "worker drained and idle; safe to stop"
	logResumed  = "worker undrained by the coordinator; polling resumes"
	drainWaitTO = 10 * time.Second
)

// drainBlockTask runs until release is closed.
type drainBlockTask struct{ release chan struct{} }

func (drainBlockTask) Name() string          { return "block" }
func (drainBlockTask) Validate([]byte) error { return nil }
func (b drainBlockTask) Execute(ctx context.Context, _ []byte) (string, error) {
	select {
	case <-b.release:
		return "done", nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// drainCoord answers the first poll with one "block" job and every later poll with 204. Its
// heartbeat body carries "draining":true while draining is set, as the V3-3b coordinator does.
type drainCoord struct {
	mu       sync.Mutex
	draining bool
	polls    int
	results  int
}

func (c *drainCoord) set(on bool) { c.mu.Lock(); c.draining = on; c.mu.Unlock() }
func (c *drainCoord) counts() (polls, results int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.polls, c.results
}

func (c *drainCoord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case strings.HasSuffix(r.URL.Path, "/heartbeat"):
		body := map[string]any{"status": "ACK"}
		if c.draining {
			body["draining"] = true
		}
		_ = json.NewEncoder(w).Encode(body)
	case strings.HasSuffix(r.URL.Path, "/poll"):
		c.polls++
		if c.polls > 1 {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"assignment": coordinator.WorkAssignment{
			JobID: "j1", AttemptID: "a1", AttemptNo: 1, LeaseToken: "t", TaskType: "block",
			Payload: json.RawMessage(`{}`), TimeoutSeconds: 60, LeaseDurationSeconds: 3600}})
	case strings.HasSuffix(r.URL.Path, "/result"):
		c.results++
	}
}

// pollSleepClock hands every poll sleep (idle or quick re-poll) to the test, which fires it; longer
// timers (renewal, delivery budget) never fire.
type pollSleepClock struct{ sleeps chan chan time.Time }

func (c pollSleepClock) NewTimer(d time.Duration) worker.Timer {
	ch := make(chan time.Time, 1)
	if d <= worker.IdlePollInterval {
		c.sleeps <- ch
	}
	return heldTimer{ch: ch}
}

func TestDrain_StopsPollingAndResumes(t *testing.T) {
	var lmu sync.Mutex
	lines := map[string]int{}
	hookLogs(t, func(msg string) { lmu.Lock(); lines[msg]++; lmu.Unlock() })
	logged := func(msg string) int { lmu.Lock(); defer lmu.Unlock(); return lines[msg] }

	coord := &drainCoord{}
	ts := httptest.NewServer(coord)
	defer ts.Close()
	release := make(chan struct{})
	reg := executor.NewRegistry()
	reg.Register(drainBlockTask{release: release})
	agent := worker.NewAgent(&config.WorkerConfig{WorkerID: "w-drain", CoordinatorURL: ts.URL, HeartbeatInterval: time.Hour, TotalSlots: 2}, reg)
	clock := pollSleepClock{sleeps: make(chan chan time.Time)}
	agent.SetClock(clock)
	waits := make(chan struct{}, 16)
	worker.SetDrainWaitHook(agent, func() { waits <- struct{}{} })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx) }()

	nextSleep := func(what string) chan time.Time {
		t.Helper()
		select {
		case s := <-clock.sleeps:
			return s
		case <-waits:
			t.Fatalf("%s: the loop waited on a drain instead of polling", what)
		case <-time.After(drainWaitTO):
			t.Fatalf("%s: timed out waiting for a poll", what)
		}
		return nil
	}
	nextWait := func(what string) {
		t.Helper()
		select {
		case <-waits:
		case <-clock.sleeps:
			polls, _ := coord.counts()
			t.Fatalf("%s: the drained worker polled (polls=%d)", what, polls)
		case <-time.After(drainWaitTO):
			t.Fatalf("%s: timed out waiting for the drain wait", what)
		}
	}
	heartbeat := func() {
		t.Helper()
		if err := worker.SendHeartbeatForTest(context.Background(), agent); err != nil {
			t.Fatalf("heartbeat: %v", err)
		}
	}
	want := func(what string, polls, results, drained, idle, resumed int) {
		t.Helper()
		p, r := coord.counts()
		if p != polls || r != results || logged(logDrained) != drained || logged(logIdle) != idle || logged(logResumed) != resumed {
			t.Fatalf("%s: polls=%d results=%d drained=%d idle=%d resumed=%d, want %d %d %d %d %d", what,
				p, r, logged(logDrained), logged(logIdle), logged(logResumed), polls, results, drained, idle, resumed)
		}
	}

	// Poll 1 starts the blocking attempt; poll 2 is a 204 and the loop sleeps.
	sleep := nextSleep("before the drain")
	want("before the drain", 2, 0, 0, 0, 0)

	coord.set(true)
	heartbeat()
	sleep <- time.Time{}
	nextWait("drained with an attempt running")
	heartbeat() // a repeated draining heartbeat logs nothing new
	want("drained, attempt running", 2, 0, 1, 0, 0)

	close(release) // the running attempt is untouched by the drain and commits
	nextWait("drained, attempt ended")
	want("drained and idle", 2, 1, 1, 1, 0)
	heartbeat()
	want("drained and idle, later heartbeat", 2, 1, 1, 1, 0)

	coord.set(false)
	heartbeat()
	sleep = nextSleep("after the undrain")
	want("undrained", 3, 1, 1, 1, 1)

	// A second drain logs both lines again (nothing runs, so idle at once).
	coord.set(true)
	heartbeat()
	sleep <- time.Time{}
	nextWait("second drain")
	want("second drain", 3, 1, 2, 2, 1)

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(drainWaitTO):
		t.Fatal("Run did not return after cancel while drained")
	}
}

// TestDrain_HeartbeatBody: the field is optional; unknown fields are ignored; a body that does not
// parse leaves the state unchanged.
func TestDrain_HeartbeatBody(t *testing.T) {
	quietLogs(t)
	steps := []struct {
		body string
		want bool
	}{
		{`{"status":"ACK"}`, false},
		{`{"status":"ACK","draining":true,"future":{"x":[1,2]},"n":3}`, true},
		{`not json`, true},
		{``, true},
		{`{"draining":false,"future":"y"}`, false},
		{`{"draining":true}`, true},
		{`{"status":"ACK","extra":1}`, false},
	}
	var mu sync.Mutex
	body := ""
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()
	agent := worker.NewAgent(&config.WorkerConfig{WorkerID: "w-hb", CoordinatorURL: ts.URL, HeartbeatInterval: time.Hour, TotalSlots: 1}, executor.NewRegistry())
	for _, s := range steps {
		mu.Lock()
		body = s.body
		mu.Unlock()
		if err := worker.SendHeartbeatForTest(context.Background(), agent); err != nil {
			t.Fatalf("heartbeat %q: %v", s.body, err)
		}
		if got := worker.DrainingForTest(agent); got != s.want {
			t.Fatalf("after body %q: draining=%v, want %v", s.body, got, s.want)
		}
	}
}
