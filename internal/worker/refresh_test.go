package worker_test

// Capability refresh (ADR-0026 Section 8a, V3-3c2) with a fake check and a fake clock: hysteresis,
// re-registration only on change, retry of a failed registration, the task kept in the registry after
// a withdrawal, and the startup reaper only on the never-advertised first pass.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

const refreshInterval = 7 * time.Minute // distinct from the reaper's 60 s, which never fires here

// refreshClock hands each recheck timer to the test; every other timer never fires.
type refreshClock struct{ ticks chan chan time.Time }

func (c refreshClock) NewTimer(d time.Duration) worker.Timer {
	ch := make(chan time.Time, 1)
	if d == refreshInterval {
		c.ticks <- ch
	}
	return heldTimer{ch: ch}
}

// regCoord records each registration's supported_tasks and answers status (0 = 200).
type regCoord struct {
	mu     sync.Mutex
	status int
	regs   [][]string
}

func (c *regCoord) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasSuffix(r.URL.Path, "/register") {
		return
	}
	var body struct {
		SupportedTasks []string `json:"supported_tasks"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.regs = append(c.regs, body.SupportedTasks)
	if c.status != 0 {
		w.WriteHeader(c.status)
	}
}

func (c *regCoord) snapshot() [][]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.regs)
}

func TestContainerRefresh_HysteresisAndReporting(t *testing.T) {
	var lmu sync.Mutex
	lines := map[string]int{}
	hookLogs(t, func(msg string) { lmu.Lock(); lines[msg]++; lmu.Unlock() })

	coord := &regCoord{}
	ts := httptest.NewServer(coord)
	defer ts.Close()
	reg := executor.NewRegistry()
	agent := worker.NewAgent(&config.WorkerConfig{WorkerID: "w-refresh", CoordinatorURL: ts.URL, TotalSlots: 1,
		HeartbeatInterval: time.Hour, ContainerRecheckInterval: refreshInterval}, reg)
	clock := refreshClock{ticks: make(chan chan time.Time, 4)}
	agent.SetClock(clock)
	task := &container.Task{Config: container.Config{AllowedImages: []string{wiringImage},
		DockerPath: "/nonexistent/docker", DockerHost: "unix:///nonexistent.sock", WorkerID: "w-refresh"}}

	var cmu sync.Mutex
	var script []error // results of the next checks, in order
	var fulls []bool   // the full flag of every check
	check := func(_ context.Context, full bool) error {
		cmu.Lock()
		defer cmu.Unlock()
		fulls = append(fulls, full)
		err := script[0]
		script = script[1:]
		return err
	}
	bad := errors.New("docker down")
	script = []error{bad} // startup check
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wait := worker.StartContainerForTest(ctx, agent, task, check)
	defer func() { cancel(); wait() }()

	next := func() chan time.Time {
		t.Helper()
		select {
		case c := <-clock.ticks:
			return c
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for the recheck timer")
			return nil
		}
	}
	// tick runs one refresh with result err and waits until that iteration is over (the next timer).
	tick := next()
	run := func(err error) {
		t.Helper()
		cmu.Lock()
		script = append(script, err)
		cmu.Unlock()
		tick <- time.Now()
		tick = next()
	}
	for _, err := range []error{nil, nil, bad, nil, bad, bad} {
		run(err)
	}
	with := []string{"echo", "sleep", "sha256_loop", "container"}
	without := []string{"echo", "sleep", "sha256_loop"}
	if got := coord.snapshot(); len(got) != 2 || !slices.Equal(got[0], with) || !slices.Equal(got[1], without) {
		t.Fatalf("registrations %v, want exactly two: add, then withdraw after two consecutive failures", got)
	}
	cmu.Lock()
	if want := []bool{true, true, false, false, false, false, false}; !slices.Equal(fulls, want) {
		t.Fatalf("full flags %v, want %v (startup reaper only until the first pass)", fulls, want)
	}
	cmu.Unlock()

	// A racing container attempt after the withdrawal still reaches the task (not "unknown task").
	payload, _ := json.Marshal(map[string]any{"image": wiringImage, "command": []string{"true"}})
	if _, _, err := reg.Execute(ctx, container.TaskName, payload, time.Second); errors.Is(err, domain.ErrUnknownTaskType) {
		t.Fatalf("container attempt after withdrawal: %v (the task left the registry)", err)
	}

	// A failed report is retried next tick; the accepted value is unchanged until it succeeds.
	coord.mu.Lock()
	coord.status = http.StatusInternalServerError
	coord.mu.Unlock()
	run(nil)
	coord.mu.Lock()
	coord.status = 0
	coord.mu.Unlock()
	run(nil)
	run(nil)
	if got := coord.snapshot(); len(got) != 4 || !slices.Equal(got[2], with) || !slices.Equal(got[3], with) {
		t.Fatalf("registrations %v, want the failed add retried once, then nothing", got)
	}
	lmu.Lock()
	defer lmu.Unlock()
	if lines["container task advertised: self-check passed"] != 2 || lines["container task withdrawn: self-check failed twice"] != 1 ||
		lines["capability change not reported; retried next tick"] != 1 {
		t.Fatalf("log lines %v", lines)
	}
}
