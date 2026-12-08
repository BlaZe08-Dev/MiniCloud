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
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/config"
	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// okTask finishes at once with a success.
type okTask struct{}

func (okTask) Name() string                                    { return "ok" }
func (okTask) Validate([]byte) error                           { return nil }
func (okTask) Execute(context.Context, []byte) (string, error) { return "done", nil }

// repollRig runs one Agent (one slot) against a scripted coordinator and a fake clock, and logs
// polls and poll sleeps in order. Script steps: "job" (result accepted), "job409" (result rejected
// with 409, so nothing is committed), "204", "500", "unhealthy". The poll after the script logs
// "end" and cancels Run. Poll sleeps fire at once; any longer timer (renewal, delivery budget)
// never fires. With hold set, a quick re-poll sleep never fires and cancels Run instead.
type repollRig struct {
	script []string
	hold   bool
	cancel context.CancelFunc

	mu    sync.Mutex
	polls int
	log   []string
}

type heldTimer struct{ ch chan time.Time }

func (t heldTimer) C() <-chan time.Time { return t.ch }
func (t heldTimer) Stop() bool          { return true }

func (r *repollRig) add(s string) {
	r.mu.Lock()
	r.log = append(r.log, s)
	r.mu.Unlock()
}

func (r *repollRig) NewTimer(d time.Duration) worker.Timer {
	if d > worker.MaxPollBackoff {
		return heldTimer{ch: make(chan time.Time)}
	}
	quick := slices.Contains(worker.QuickRepollDelaysForTest[:], d)
	switch {
	case quick || d == worker.IdlePollInterval:
		r.add("sleep:" + d.String())
	default:
		r.add("sleep:backoff") // a jittered poll backoff, in [IdlePollInterval/2, MaxPollBackoff]
	}
	if quick && r.hold {
		r.cancel()
		return heldTimer{ch: make(chan time.Time)}
	}
	ch := make(chan time.Time, 1)
	ch <- time.Time{}
	return heldTimer{ch: ch}
}

func (r *repollRig) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	parts := strings.Split(strings.Trim(req.URL.Path, "/"), "/")
	switch {
	case req.URL.Path == "/v1/workers/register" || (len(parts) == 4 && parts[3] == "heartbeat"):
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ACK"})
	case len(parts) == 4 && parts[3] == "poll":
		r.mu.Lock()
		step := "end"
		if r.polls < len(r.script) {
			step = r.script[r.polls]
		}
		r.polls++
		n := r.polls
		r.mu.Unlock()
		r.add("poll:" + step)
		switch step {
		case "job", "job409":
			id := fmt.Sprintf("%s-%d", step, n)
			_ = json.NewEncoder(w).Encode(map[string]any{"assignment": coordinator.WorkAssignment{
				JobID: id, AttemptID: "a-" + id, AttemptNo: 1, LeaseToken: "t", TaskType: "ok",
				Payload: json.RawMessage(`{}`), TimeoutSeconds: 60, LeaseDurationSeconds: 3600}})
		case "500":
			w.WriteHeader(http.StatusInternalServerError)
		case "unhealthy":
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": "WORKER_UNHEALTHY", "message": "x"}})
		case "end":
			r.cancel()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	case len(parts) == 6 && parts[5] == "result":
		if strings.HasPrefix(parts[2], "job409") {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

// run runs the agent until the script ends and returns the log up to (not including) "poll:end".
func (r *repollRig) run(t *testing.T) []string {
	t.Helper()
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(io.Discard, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	ts := httptest.NewServer(r)
	defer ts.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.cancel = cancel
	reg := executor.NewRegistry()
	reg.Register(okTask{})
	agent := worker.NewAgent(&config.WorkerConfig{WorkerID: "w-repoll", CoordinatorURL: ts.URL, HeartbeatInterval: time.Hour, TotalSlots: 1}, reg)
	agent.SetClock(r)
	done := make(chan error, 1)
	go func() { done <- agent.Run(ctx) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("Run did not return after cancel")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if i := slices.Index(r.log, "poll:end"); i >= 0 {
		return r.log[:i]
	}
	return r.log
}

func TestRepoll(t *testing.T) {
	cases := []struct {
		name   string
		script []string
		want   []string
	}{
		{"a: after a commit, three quick re-polls then the idle interval",
			[]string{"job", "204", "204", "204", "204", "204"},
			[]string{"poll:job", "poll:204", "sleep:10ms", "poll:204", "sleep:20ms", "poll:204", "sleep:40ms", "poll:204", "sleep:200ms", "poll:204", "sleep:200ms"}},
		{"b: an idle worker that has not committed polls every 200 ms",
			[]string{"204", "204", "204", "204"},
			[]string{"poll:204", "sleep:200ms", "poll:204", "sleep:200ms", "poll:204", "sleep:200ms", "poll:204", "sleep:200ms"}},
		{"b: a result that is not committed (409) arms nothing",
			[]string{"job409", "204", "204"},
			[]string{"poll:job409", "poll:204", "sleep:200ms", "poll:204", "sleep:200ms"}},
		{"c: a failed poll after a commit backs off and clears the quick re-polls",
			[]string{"job", "500", "204", "204"},
			[]string{"poll:job", "poll:500", "sleep:backoff", "poll:204", "sleep:200ms", "poll:204", "sleep:200ms"}},
		{"c: WORKER_UNHEALTHY after a commit waits the idle interval and clears the quick re-polls",
			[]string{"job", "unhealthy", "204"},
			[]string{"poll:job", "poll:unhealthy", "sleep:200ms", "poll:204", "sleep:200ms"}},
		{"c: a failed quick re-poll backs off",
			[]string{"job", "204", "500", "204"},
			[]string{"poll:job", "poll:204", "sleep:10ms", "poll:500", "sleep:backoff", "poll:204", "sleep:200ms"}},
		{"d: work received resets the quick re-polls",
			[]string{"job", "204", "job409", "204", "204"},
			[]string{"poll:job", "poll:204", "sleep:10ms", "poll:job409", "poll:204", "sleep:200ms", "poll:204", "sleep:200ms"}},
		{"d: a new commit re-arms the full series",
			[]string{"job", "204", "204", "job", "204", "204"},
			[]string{"poll:job", "poll:204", "sleep:10ms", "poll:204", "sleep:20ms", "poll:job", "poll:204", "sleep:10ms", "poll:204", "sleep:20ms"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := (&repollRig{script: tc.script}).run(t)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("log\n got  %v\n want %v", got, tc.want)
			}
		})
	}
}

// TestRepoll_ShutdownDuringQuickDelay: a cancel while the loop waits on a quick re-poll delay ends
// Run at once; the delay's timer never fires here, so a wait that ignored ctx would hang.
func TestRepoll_ShutdownDuringQuickDelay(t *testing.T) {
	r := &repollRig{script: []string{"job", "204", "204"}, hold: true}
	got := r.run(t)
	want := []string{"poll:job", "poll:204", "sleep:10ms"}
	if !slices.Equal(got, want) {
		t.Fatalf("log\n got  %v\n want %v", got, want)
	}
}
