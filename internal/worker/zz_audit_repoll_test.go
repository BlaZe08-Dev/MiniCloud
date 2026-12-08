package worker_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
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
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// gateTask blocks Execute until release is closed (used to control commit timing in multi-slot tests).
type gateTask struct {
	release chan struct{}
	started chan struct{}
}

func (g *gateTask) Name() string          { return "gate" }
func (g *gateTask) Validate([]byte) error { return nil }
func (g *gateTask) Execute(ctx context.Context, _ []byte) (string, error) {
	if g.started != nil {
		select {
		case g.started <- struct{}{}:
		default:
		}
	}
	if g.release != nil {
		select {
		case <-g.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return "done", nil
}

// TestAuditRepoll_MultiSlotBurstBounded verifies that even when N=4 slots commit in a row,
// quick re-polls remain bounded (at most 3 per commit, and 3 total if all N commit before any 204).
func TestAuditRepoll_MultiSlotBurstBounded(t *testing.T) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(prev)

	const numJobs = 4
	var committed atomic.Int32
	allDone := make(chan struct{})
	var polls atomic.Int32

	var mu sync.Mutex
	var sleeps []time.Duration
	var stopped atomic.Bool

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		switch {
		case r.URL.Path == "/v1/workers/register" || (len(parts) == 4 && parts[3] == "heartbeat"):
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ACK"})
		case len(parts) == 4 && parts[3] == "poll":
			n := polls.Add(1)
			if n <= numJobs {
				id := fmt.Sprintf("j-%d", n)
				_ = json.NewEncoder(w).Encode(map[string]any{"assignment": coordinator.WorkAssignment{
					JobID: id, AttemptID: "a-" + id, AttemptNo: 1, LeaseToken: "t", TaskType: "ok",
					Payload: json.RawMessage(`{}`), TimeoutSeconds: 60, LeaseDurationSeconds: 3600}})
				return
			}
			// Wait for all 4 attempts to finish deliverResult + SetRepollsLeft before 204s.
			<-allDone
			if n > numJobs+5 {
				stopped.Store(true)
				cancel()
			}
			w.WriteHeader(http.StatusNoContent)
		case len(parts) == 6 && parts[5] == "result":
			w.WriteHeader(http.StatusOK)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer ts.Close()

	clk := &auditClock{
		onTimer: func(d time.Duration) worker.Timer {
			if d > worker.MaxPollBackoff {
				return heldTimer{ch: make(chan time.Time)}
			}
			if !stopped.Load() {
				mu.Lock()
				sleeps = append(sleeps, d)
				mu.Unlock()
			}
			ch := make(chan time.Time, 1)
			ch <- time.Time{}
			return heldTimer{ch: ch}
		},
	}

	reg := executor.NewRegistry()
	reg.Register(okTask{})
	agent := worker.NewAgent(&config.WorkerConfig{
		WorkerID:          "w-burst",
		CoordinatorURL:    ts.URL,
		HeartbeatInterval: time.Hour,
		TotalSlots:        numJobs,
	}, reg)
	agent.SetClock(clk)
	worker.SetAttemptDoneHook(agent, func() {
		if committed.Add(1) == numJobs {
			close(allDone)
		}
	})

	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("Run did not return")
	}

	mu.Lock()
	defer mu.Unlock()
	want := []time.Duration{
		10 * time.Millisecond,
		20 * time.Millisecond,
		40 * time.Millisecond,
		worker.IdlePollInterval,
		worker.IdlePollInterval,
	}
	if !slices.Equal(sleeps, want) {
		t.Fatalf("sleeps\n got  %v\n want %v", sleeps, want)
	}
}

// TestAuditRepoll_CancelledCtxNoBusyPoll verifies that cancelling ctx during idleSleep
// (200ms or quick delay) returns Run immediately with zero extra polls after cancel.
func TestAuditRepoll_CancelledCtxNoBusyPoll(t *testing.T) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(prev)

	var pollsAfterCancel atomic.Int32
	var cancelled atomic.Bool

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		switch {
		case r.URL.Path == "/v1/workers/register" || (len(parts) == 4 && parts[3] == "heartbeat"):
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ACK"})
		case len(parts) == 4 && parts[3] == "poll":
			if cancelled.Load() {
				pollsAfterCancel.Add(1)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer ts.Close()

	inSleep := make(chan struct{}, 1)
	clk := &auditClock{
		onTimer: func(d time.Duration) worker.Timer {
			if d > worker.MaxPollBackoff {
				return heldTimer{ch: make(chan time.Time)}
			}
			select {
			case inSleep <- struct{}{}:
			default:
			}
			return heldTimer{ch: make(chan time.Time)} // never fires
		},
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	agent := worker.NewAgent(&config.WorkerConfig{
		WorkerID:          "w-cancel",
		CoordinatorURL:    ts.URL,
		HeartbeatInterval: time.Hour,
		TotalSlots:        1,
	}, executor.NewRegistry())
	agent.SetClock(clk)

	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx) }()

	<-inSleep
	cancelled.Store(true)
	cancel()

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Run did not return after cancel")
	}

	if n := pollsAfterCancel.Load(); n != 0 {
		t.Fatalf("expected 0 polls after cancel, got %d", n)
	}
}

// TestAuditRepoll_MultiSlotAlreadySleepingNotWoken demonstrates Attack 6:
// with TotalSlots=2, when the poll loop is already sleeping 200ms and the other slot commits,
// the in-flight 200ms sleep is not cut short; only the subsequent empty poll uses 10ms.
func TestAuditRepoll_MultiSlotAlreadySleepingNotWoken(t *testing.T) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(prev)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var polls atomic.Int32
	committed := make(chan struct{})
	sleepStarted := make(chan struct{})
	sleepRelease := make(chan time.Time, 1)

	var mu sync.Mutex
	var sleeps []time.Duration
	var stopped atomic.Bool

	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
		switch {
		case r.URL.Path == "/v1/workers/register" || (len(parts) == 4 && parts[3] == "heartbeat"):
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ACK"})
		case len(parts) == 4 && parts[3] == "poll":
			n := polls.Add(1)
			if n == 1 {
				_ = json.NewEncoder(w).Encode(map[string]any{"assignment": coordinator.WorkAssignment{
					JobID: "j-slow", AttemptID: "a-slow", AttemptNo: 1, LeaseToken: "t", TaskType: "gate",
					Payload: json.RawMessage(`{}`), TimeoutSeconds: 60, LeaseDurationSeconds: 3600}})
				return
			}
			if n >= 4 {
				stopped.Store(true)
				cancel()
			}
			w.WriteHeader(http.StatusNoContent)
		case len(parts) == 6 && parts[5] == "result":
			w.WriteHeader(http.StatusOK)
			close(committed)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer ts.Close()

	clk := &auditClock{
		onTimer: func(d time.Duration) worker.Timer {
			if d > worker.MaxPollBackoff {
				return heldTimer{ch: make(chan time.Time)}
			}
			if !stopped.Load() {
				mu.Lock()
				idx := len(sleeps)
				sleeps = append(sleeps, d)
				mu.Unlock()
				if idx == 0 {
					close(sleepStarted)
					return heldTimer{ch: sleepRelease}
				}
			}
			ch := make(chan time.Time, 1)
			ch <- time.Time{}
			return heldTimer{ch: ch}
		},
	}

	taskRelease := make(chan struct{})
	reg := executor.NewRegistry()
	reg.Register(&gateTask{release: taskRelease})

	agent := worker.NewAgent(&config.WorkerConfig{
		WorkerID:          "w-multislot",
		CoordinatorURL:    ts.URL,
		HeartbeatInterval: time.Hour,
		TotalSlots:        2,
	}, reg)
	agent.SetClock(clk)

	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx) }()

	// 1. Poll 2 returned 204 and entered the 200ms sleep.
	<-sleepStarted
	// 2. Now let slot 1 finish and commit while poll loop is sleeping 200ms.
	close(taskRelease)
	<-committed
	// 3. Give Run a brief moment; it must still be blocked on the 200ms sleep (not woken).
	select {
	case <-done:
		t.Fatalf("Run exited before 200ms sleep was released")
	case <-time.After(30 * time.Millisecond):
	}
	if got := polls.Load(); got != 2 {
		t.Fatalf("expected still 2 polls while 200ms sleep is in flight, got %d", got)
	}
	// 4. Release the 200ms sleep; next 204 uses 10ms quick re-poll.
	sleepRelease <- time.Time{}

	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("Run did not return")
	}

	mu.Lock()
	defer mu.Unlock()
	want := []time.Duration{worker.IdlePollInterval, 10 * time.Millisecond}
	if !slices.Equal(sleeps, want) {
		t.Fatalf("sleeps\n got  %v\n want %v", sleeps, want)
	}
}

// TestAuditRepoll_IdleWorkerPollsAt200msRealClock verifies with the real clock that an idle
// worker with no commits polls at ~200 ms (~5 polls/s).
func TestAuditRepoll_IdleWorkerPollsAt200msRealClock(t *testing.T) {
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	defer slog.SetDefault(prev)

	var polls atomic.Int32
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/poll") {
			polls.Add(1)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ACK"})
	}))
	defer ts.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
	defer cancel()

	agent := worker.NewAgent(&config.WorkerConfig{
		WorkerID:          "w-idle-real",
		CoordinatorURL:    ts.URL,
		HeartbeatInterval: time.Hour,
		TotalSlots:        1,
	}, executor.NewRegistry())

	if err := agent.Run(ctx); err != nil {
		t.Fatalf("Run: %v", err)
	}
	// At 200ms interval over 1s, expected is 5-6 polls (initial + ~5 sleeps).
	if n := polls.Load(); n < 4 || n > 7 {
		t.Fatalf("expected 4..7 idle polls in 1s, got %d", n)
	}
}

type auditClock struct {
	onTimer func(time.Duration) worker.Timer
}

func (c *auditClock) NewTimer(d time.Duration) worker.Timer {
	return c.onTimer(d)
}
