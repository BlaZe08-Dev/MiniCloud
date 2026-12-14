package worker_test

import (
	"context"
	"math"
	"slices"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor/container"
	"github.com/BlaZe08-Dev/MiniCloud/internal/worker"
)

// V3-1f: the final memory check adds container.ContainerOverheadMB to a container job's memory_mb.

// oasg is dasg for the given task type.
func oasg(id, taskType string, memMB int64) *coordinator.WorkAssignment {
	a := dasg(id, mem(memMB), rcOK)
	a.TaskType = taskType
	return a
}

func TestWorker_Check_ContainerOverhead(t *testing.T) {
	const memMB = 64
	fit := rcOK.MemoryReserveMB + memMB // room for the job without the overhead
	cases := []struct {
		name     string
		taskType string
		availMB  int64
		run      bool
	}{
		{"container fits only without the overhead: declines", container.TaskName, fit + container.ContainerOverheadMB - 1, false},
		{"container fits with the overhead: runs", container.TaskName, fit + container.ContainerOverheadMB, true},
		{"other task at exact fit: runs (no overhead)", "spy", fit, true},
		{"other task one MiB short: declines", "spy", fit - 1, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			name := c.taskType
			if name == "spy" {
				name = ""
			}
			r := newCRigNamed(t, &memProbe{avail: availMiB(c.availMB)}, 1, name)
			r.agent.ExecuteAndReport(context.Background(), oasg("a1", c.taskType, memMB))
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
		r := newCRigNamed(t, &memProbe{avail: availMiB(c.availMB)}, 2, container.TaskName)
		r.spy.release = make(chan struct{})
		r.spy.started = make(chan string, 2)
		ctx := context.Background()
		d1 := r.runAsync(ctx, oasg("a1", container.TaskName, memMB))
		<-r.spy.started
		d2 := r.runAsync(ctx, oasg("a2", container.TaskName, memMB))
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

// TestWorker_Check_ContainerOverhead_NoWrap: a container demand near MaxInt64 saturates instead of
// wrapping negative, and declines memory.
func TestWorker_Check_ContainerOverhead_NoWrap(t *testing.T) {
	r := newCRigNamed(t, &memProbe{avail: ptrI(math.MaxInt64)}, 1, container.TaskName)
	r.agent.ExecuteAndReport(context.Background(), oasg("a1", container.TaskName, math.MaxInt64-1))
	if got := declineReasons(r.coord); !slices.Equal(got, []string{"memory"}) || r.spy.calls.Load() != 0 {
		t.Fatalf("declines %v executions %d, want [memory] and 0", got, r.spy.calls.Load())
	}
}
