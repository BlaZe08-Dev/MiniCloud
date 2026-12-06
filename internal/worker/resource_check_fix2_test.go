package worker_test

import (
	"context"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// Fix round 2 of V2-3d2b: copies of one attempt (F-3) and the checkMu barrier (M25).

// TestWorker_Check_DuplicateAttempt_StillCounted: two copies of attempt "dup" (600 MiB) run on a
// worker with room for one (1000 - 100 reserve). When the first copy ends, the second still runs and
// its demand still counts: a concurrent "other" (600 MiB) declines memory. When both end, no record
// is left.
func TestWorker_Check_DuplicateAttempt_StillCounted(t *testing.T) {
	r := newCRig(t, &memProbe{avail: availMiB(1000)}, 3)
	gates := []chan struct{}{make(chan struct{}), make(chan struct{})}
	in := make(chan int64, 3)
	var k atomic.Int64
	r.spy.onRun = func() {
		i := k.Add(1) - 1
		in <- i
		if i < 2 {
			<-gates[i]
		}
	}
	ctx := context.Background()
	d1 := r.runAsync(ctx, dasg("dup", mem(600), rcOK))
	<-in
	d2 := r.runAsync(ctx, dasg("dup", mem(600), rcOK))
	<-in
	if n := worker.CheckedForTest(r.agent); n != 1 {
		t.Fatalf("records with two copies running = %d, want 1", n)
	}
	close(gates[0])
	<-d1
	if n := worker.CheckedForTest(r.agent); n != 1 {
		t.Errorf("records after the first copy ended = %d, want 1 (the second copy still runs)", n)
	}
	r.agent.ExecuteAndReport(ctx, dasg("other", mem(600), rcOK))
	if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) || r.spy.calls.Load() != 2 {
		t.Fatalf("other: declines %v executions %d, want [memory] and 2 (recent demand undercounted)", got, r.spy.calls.Load())
	}
	close(gates[1])
	<-d2
	if n := worker.CheckedForTest(r.agent); n != 0 {
		t.Fatalf("records after both copies ended = %d, want 0", n)
	}
}

// TestWorker_Check_DuplicateAttempt_RecordRemovedOnEveryExit: two copies of one attempt both end by
// success, panic or a lost lease, or the second copy declines; afterwards no record is left.
func TestWorker_Check_DuplicateAttempt_RecordRemovedOnEveryExit(t *testing.T) {
	for _, exit := range []string{"success", "panic", "lost lease", "second declines"} {
		t.Run(exit, func(t *testing.T) {
			p := &memProbe{avail: availMiB(1000)}
			r := newCRig(t, p, 2)
			r.spy.release = make(chan struct{})
			r.spy.started = make(chan string, 2)
			switch exit {
			case "panic":
				r.spy.panics = true
			case "lost lease":
				r.coord.renew = func(int) (int, string) { return http.StatusConflict, "LEASE_EXPIRED" }
			}
			run := func() chan struct{} {
				done := make(chan struct{})
				go func() {
					defer close(done)
					defer func() { _ = recover() }()
					r.agent.ExecuteAndReport(context.Background(), dasg("dup", mem(500), rcOK))
				}()
				return done
			}
			d1 := run()
			<-r.spy.started
			if exit == "second declines" {
				p.set(availMiB(0))
			}
			d2 := run()
			if exit == "second declines" {
				<-d2
				if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) {
					t.Fatalf("second copy: declines %v, want [memory]", got)
				}
			} else {
				<-r.spy.started
			}
			if n := worker.CheckedForTest(r.agent); n != 1 {
				t.Fatalf("records while running = %d, want 1", n)
			}
			if exit == "lost lease" {
				r.stepUntil(d1, time.Second)
				r.stepUntil(d2, time.Second)
				if r.coord.count("result") != 0 {
					t.Fatalf("results %d after a lost lease", r.coord.count("result"))
				}
			} else {
				close(r.spy.release)
			}
			<-d1
			<-d2
			if n := worker.CheckedForTest(r.agent); n != 0 {
				t.Fatalf("records after %s = %d, want 0", exit, n)
			}
		})
	}
}

// gateProbe blocks its first Telemetry call: it signals inside, then waits for gate (or its
// context). Later calls answer at once.
type gateProbe struct {
	memProbe
	inside, gate chan struct{}
	once         sync.Once
}

func (p *gateProbe) Telemetry(ctx context.Context) (domain.NodeTelemetry, error) {
	first := false
	p.once.Do(func() { first = true })
	if first {
		close(p.inside)
		select {
		case <-p.gate:
		case <-ctx.Done():
		}
	}
	return p.memProbe.Telemetry(ctx)
}

// TestWorker_Check_CheckMu_Barrier: attempt A is inside the probe; attempt B, arriving now, waits on
// the check lock: after 200 ms it has neither called the probe nor sent anything. Released, A passes
// and B sees A's demand and declines memory (room for one 500 MiB). Without the lock B does not wait:
// it fails at once on the busy probe and declines. Deterministic: no timing decides the order.
func TestWorker_Check_CheckMu_Barrier(t *testing.T) {
	p := &gateProbe{memProbe: memProbe{avail: availMiB(1000)}, inside: make(chan struct{}), gate: make(chan struct{})}
	r := newCRig(t, p, 2)
	r.spy.release = make(chan struct{})
	r.spy.started = make(chan string, 2)
	ctx := context.Background()
	dA := r.runAsync(ctx, dasg("a", mem(500), rcOK))
	<-p.inside
	dB := r.runAsync(ctx, dasg("b", mem(500), rcOK))
	select {
	case <-dB:
		t.Fatalf("B returned while A held the check (declines %v)", declineReasons(r.coord))
	case <-time.After(200 * time.Millisecond):
	}
	if p.n() != 0 || r.coord.count("decline") != 0 || r.spy.calls.Load() != 0 {
		t.Fatalf("while A is inside: probe calls returned %d, declines %d, executions %d; want 0, 0, 0", p.n(), r.coord.count("decline"), r.spy.calls.Load())
	}
	close(p.gate)
	<-r.spy.started
	<-dB
	if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) || r.spy.calls.Load() != 1 || p.n() != 2 {
		t.Fatalf("declines %v executions %d probe calls %d; want [memory], 1, 2", got, r.spy.calls.Load(), p.n())
	}
	close(r.spy.release)
	<-dA
}
