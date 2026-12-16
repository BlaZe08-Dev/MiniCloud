package main

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeDrainCoordinator answers the drain routes and GET /v1/workers. w1 is busy (1 of 2 slots free)
// for the first busyReads list reads, then idle; status is the status it reports.
type fakeDrainCoordinator struct {
	mu        sync.Mutex
	calls     []string
	reads     int
	busyReads int
	status    string
}

func (f *fakeDrainCoordinator) start(t *testing.T) {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.calls = append(f.calls, r.Method+" "+r.URL.Path)
		switch {
		case r.Method == "POST" && strings.HasPrefix(r.URL.Path, "/v1/admin/workers/w_nope/"):
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprint(w, `{"error":{"code":"WORKER_NOT_FOUND","message":"worker not found"}}`)
		case r.Method == "POST" && r.URL.Path == "/v1/admin/workers/w1/drain":
			fmt.Fprint(w, `{"draining":true,"worker_id":"w1"}`)
		case r.Method == "POST" && r.URL.Path == "/v1/admin/workers/w1/undrain":
			fmt.Fprint(w, `{"draining":false,"worker_id":"w1"}`)
		case r.Method == "GET" && r.URL.Path == "/v1/workers":
			f.reads++
			avail := 2
			if f.reads <= f.busyReads {
				avail = 1
			}
			fmt.Fprintf(w, `{"workers":[{"id":"w0","status":"HEALTHY","total_slots":1,"available_slots":1},{"id":"w1","status":%q,"total_slots":2,"available_slots":%d}]}`, f.status, avail)
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("MINICLOUD_COORDINATOR_URL", srv.URL)
	t.Setenv("MINICLOUD_CA_FILE", "")
	old := drainPollInterval
	drainPollInterval = 5 * time.Millisecond
	t.Cleanup(func() { drainPollInterval = old })
}

// TestMC_AdminWorkerDrain (ADR-0026 Section 7.2): drain and undrain call their route once; --wait
// reads GET /v1/workers until the worker is DRAINING with every slot free; --timeout expiry exits 2
// with a message saying the drain stays; a worker undrained by someone else while waiting, an unknown
// worker and bad arguments exit 1.
func TestMC_AdminWorkerDrain(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		busyReads int
		status    string
		code      int
		out, errs string
		reads     int // GET /v1/workers calls; -1: at least 2
	}{
		{"drain", []string{"drain", "w1"}, 0, "DRAINING", 0, "worker drained: w1", "", 0},
		{"undrain", []string{"undrain", "w1"}, 0, "HEALTHY", 0, "worker undrained: w1", "", 0},
		{"wait idle", []string{"drain", "w1", "--wait"}, 3, "DRAINING", 0, "worker drained and idle: w1", "", 4},
		{"wait timeout", []string{"drain", "w1", "--wait", "--timeout", "50ms"}, 1 << 30, "DRAINING", exitDrainWaitTimeout, "worker drained: w1", "timed out waiting", -1},
		{"undrained while waiting", []string{"drain", "w1", "--wait"}, 1 << 30, "HEALTHY", 1, "", "no longer draining", 1},
		{"unknown worker", []string{"drain", "w_nope"}, 0, "", 1, "", "HTTP 404", 0},
		{"unknown worker undrain", []string{"undrain", "w_nope"}, 0, "", 1, "", "HTTP 404", 0},
		{"no id", []string{"drain"}, 0, "", 1, "", "exactly one id", 0},
		{"bad timeout", []string{"drain", "w1", "--wait", "--timeout", "0s"}, 0, "", 1, "", "bad arguments", 0},
		{"bad id", []string{"undrain", "w/1"}, 0, "", 1, "", "exactly one id", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeDrainCoordinator{busyReads: c.busyReads, status: c.status}
			f.start(t)
			out, errs, code := run(t, handleAdmin, append([]string{"worker"}, c.args...)...)
			if code != c.code || !strings.Contains(out, c.out) || !strings.Contains(errs, c.errs) {
				t.Fatalf("exit %d (want %d)\nstdout %q (want %q)\nstderr %q (want %q)", code, c.code, out, c.out, errs, c.errs)
			}
			if (c.reads >= 0 && f.reads != c.reads) || (c.reads < 0 && f.reads < 2) {
				t.Fatalf("GET /v1/workers read %d times, want %d; calls %v", f.reads, c.reads, f.calls)
			}
		})
	}
}
