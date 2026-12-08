package worker_test

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// TestAudit_FLAKY5_AbandonedProbeKeepsBusyNoGoroutineLeak (FLAKY-5 audit, Attack 1b/1c):
// a probe that ignores its context keeps probeBusy true until it returns, in-between calls get
// ErrProbeBusyForTest at once without stacking goroutines, and once the abandoned probe returns
// its late send hits the buffered channel and exits without leaking a goroutine.
func TestAudit_FLAKY5_AbandonedProbeKeepsBusyNoGoroutineLeak(t *testing.T) {
	hang := make(chan struct{})
	closed := false
	t.Cleanup(func() {
		if !closed {
			close(hang)
		}
	})
	p := &memProbe{avail: availMiB(1000), hang: hang}
	r := newCRig(t, p, 1)

	runtime.GC()
	time.Sleep(10 * time.Millisecond)
	before := runtime.NumGoroutine()

	// First call blocks past probeCallTimeout (2s) and abandons the probe goroutine.
	if _, err := worker.SampleMemoryForTest(context.Background(), r.agent); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timed-out sampleMemory err = %v, want context.DeadlineExceeded", err)
	}

	// While the probe has not returned, 20 calls must fail at once with ErrProbeBusyForTest and
	// must not invoke Telemetry again or stack goroutines.
	start := time.Now()
	for i := 0; i < 20; i++ {
		_, err := worker.SampleMemoryForTest(context.Background(), r.agent)
		if !errors.Is(err, worker.ErrProbeBusyForTest) {
			t.Fatalf("while hung call %d: err = %v, want ErrProbeBusyForTest", i, err)
		}
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("20 busy calls took %v, want immediate return", elapsed)
	}
	if calls := p.n(); calls != 1 {
		t.Fatalf("probe calls while hung = %d, want 1", calls)
	}
	if g := runtime.NumGoroutine(); g > before+2 {
		t.Fatalf("goroutines while hung = %d, before = %d (stacked goroutines?)", g, before)
	}

	// Let the hung probe return: its late send must hit the buffered channel, clear probeBusy,
	// and let the goroutine exit cleanly.
	p.mu.Lock()
	p.hang = nil
	p.mu.Unlock()
	close(hang)
	closed = true

	var recovered bool
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		avail, err := worker.SampleMemoryForTest(context.Background(), r.agent)
		if err == nil && avail != nil && *avail == 1000*cMiB {
			recovered = true
			break
		}
		if !errors.Is(err, worker.ErrProbeBusyForTest) {
			t.Fatalf("unexpected error waiting for recovery: %v", err)
		}
	}
	if !recovered {
		t.Fatal("probe remained busy after hung Telemetry returned")
	}

	leaked := true
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		runtime.Gosched()
		if runtime.NumGoroutine() <= before {
			leaked = false
			break
		}
	}
	if leaked {
		t.Fatalf("goroutine leak after abandoned probe returned: before=%d after=%d", before, runtime.NumGoroutine())
	}
}
