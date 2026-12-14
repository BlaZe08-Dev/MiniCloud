package worker_test

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// V3-1f: the final memory check adds a task's HostOverheadMB (the container task's
// container.ContainerOverheadMB) to the job's memory_mb. This file is a test, so it may import the
// container package; cmd/worker may not (OD-30 C).

// ovSpy is the spy with a host overhead, as the container task has.
type ovSpy struct {
	*spyTask
	o int64
}

func (s ovSpy) HostOverheadMB() int64 { return s.o }

func withOverhead(o int64) func(*spyTask) executor.Task {
	return func(s *spyTask) executor.Task { return ovSpy{s, o} }
}

func TestWorker_Check_ContainerTaskOverhead(t *testing.T) {
	if got := (&container.Task{}).HostOverheadMB(); got != container.ContainerOverheadMB || got <= 0 {
		t.Fatalf("container.Task HostOverheadMB = %d, want ContainerOverheadMB %d (> 0)", got, container.ContainerOverheadMB)
	}
}

func TestWorker_Check_ContainerOverhead(t *testing.T) {
	const memMB = 64
	const o = container.ContainerOverheadMB
	fit := rcOK.MemoryReserveMB + memMB // room for the job without the overhead
	cases := []struct {
		name    string
		wrap    func(*spyTask) executor.Task
		availMB int64
		run     bool
	}{
		{"container fits only without the overhead: declines", withOverhead(o), fit + o - 1, false},
		{"container fits with the overhead: runs", withOverhead(o), fit + o, true},
		{"other task at exact fit: runs (no overhead)", nil, fit, true},
		{"other task one MiB short: declines", nil, fit - 1, false},
		{"negative overhead does not lower the demand", withOverhead(-10), fit - 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newCRigTask(t, &memProbe{avail: availMiB(c.availMB)}, 1, c.wrap)
			r.agent.ExecuteAndReport(context.Background(), dasg("a1", mem(memMB), rcOK))
			if got := r.spy.calls.Load() == 1; got != c.run {
				t.Fatalf("executions %d, want run=%v; declines %v", r.spy.calls.Load(), c.run, declineReasons(r.coord))
			}
			if !c.run {
				if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) || r.coord.count("result") != 0 {
					t.Fatalf("declines %v results %d, want [memory] and 0", got, r.coord.count("result"))
				}
			}
		})
	}
}

// TestWorker_Check_ContainerOverhead_CountsInRecent: a running container attempt's recorded demand
// includes the overhead, so a second container job on the same worker sees it.
func TestWorker_Check_ContainerOverhead_CountsInRecent(t *testing.T) {
	const memMB = 64
	per := int64(memMB + container.ContainerOverheadMB)
	for _, c := range []struct {
		availMB int64
		second  bool
	}{{rcOK.MemoryReserveMB + 2*per, true}, {rcOK.MemoryReserveMB + 2*per - 1, false}} {
		r := newCRigTask(t, &memProbe{avail: availMiB(c.availMB)}, 2, withOverhead(container.ContainerOverheadMB))
		r.spy.release = make(chan struct{})
		r.spy.started = make(chan string, 2)
		ctx := context.Background()
		d1 := r.runAsync(ctx, dasg("a1", mem(memMB), rcOK))
		<-r.spy.started
		d2 := r.runAsync(ctx, dasg("a2", mem(memMB), rcOK))
		if c.second {
			select {
			case <-r.spy.started:
			case <-time.After(5 * time.Second):
				t.Fatalf("avail %d: second attempt did not run; declines %v", c.availMB, declineReasons(r.coord))
			}
		} else {
			select {
			case <-d2:
			case <-r.spy.started:
				close(r.spy.release)
				t.Fatalf("avail %d: second attempt ran, want a memory decline", c.availMB)
			}
			if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) {
				t.Fatalf("avail %d: declines %v, want [memory]", c.availMB, got)
			}
		}
		close(r.spy.release)
		<-d1
		<-d2
		if n := worker.CheckedForTest(r.agent); n != 0 {
			t.Fatalf("records after both ended = %d", n)
		}
	}
}

// TestWorker_Check_ContainerOverhead_NoWrap: a demand near MaxInt64 plus the overhead saturates
// instead of wrapping negative, and declines memory.
func TestWorker_Check_ContainerOverhead_NoWrap(t *testing.T) {
	r := newCRigTask(t, &memProbe{avail: ptrI(math.MaxInt64)}, 1, withOverhead(container.ContainerOverheadMB))
	r.agent.ExecuteAndReport(context.Background(), dasg("a1", mem(math.MaxInt64-1), rcOK))
	if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) || r.spy.calls.Load() != 0 {
		t.Fatalf("declines %v executions %d, want [memory] and 0", got, r.spy.calls.Load())
	}
}
