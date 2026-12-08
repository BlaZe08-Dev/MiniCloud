package coordinator_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
)

// TestAuditRRWake_RunningCancelThenSweptLeaseKicks (Attack B.3): cancelling a RUNNING job moves it
// to CANCEL_REQUESTED without kicking; when the lease later expires and the sweeper sweeps that
// attempt, the slot frees and the sweeper kicks.
func TestAuditRRWake_RunningCancelThenSweptLeaseKicks(t *testing.T) {
	repo := newSweepFakeRepo()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetGracePeriods(0, sweepWindow)
	sw := svc.NewLeaseSweeper(sweepInterval)
	ctx := context.Background()

	if err := svc.RegisterWorker(ctx, &domain.Worker{
		ID: "w_1", Version: "1", TotalSlots: 1, SupportedTasks: []string{"echo"},
	}); err != nil {
		t.Fatal(err)
	}
	a := wakeClaim(t, svc, nil)

	// Cancelling a RUNNING job must NOT kick (slot is still held).
	if wakeKicks(t, svc, func() error {
		job, err := svc.CancelJob(ctx, a.JobID)
		if err != nil {
			return err
		}
		if job.State != domain.StateCancelRequested {
			t.Fatalf("job.State = %s, want %s", job.State, domain.StateCancelRequested)
		}
		return nil
	}, false) {
		t.Fatal("cancel of a RUNNING job sent a kick")
	}

	// Sweeping the expired attempt frees the slot and must kick.
	swept := domain.SweepResult{
		Candidates: 1,
		Swept:      []domain.SweepOutcome{{JobID: a.JobID, AttemptID: a.AttemptID}},
	}
	if !wakeKicks(t, svc, func() error {
		repo.set(sweepBase, nil, nil, swept)
		return sw.Tick(ctx)
	}, false) {
		t.Fatal("sweeper tick after expired CANCEL_REQUESTED attempt sent no kick")
	}
}

// TestAuditRRWake_FifoPullLeavesKickUnread (Attack B.5): under fifo_pull no assignment loop runs,
// so slot-freeing kicks sit in the 1-slot buffer unread and never block callers.
func TestAuditRRWake_FifoPullLeavesKickUnread(t *testing.T) {
	svc := wakeService(t)
	if err := svc.SetDispatchPolicy(domain.DispatchPolicyFifoPull); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	svc.TakeAssignKickForTest()

	a := wakeClaim(t, svc, nil)
	if _, err := svc.CommitResult(ctx, a.JobID, a.AttemptID, a.LeaseToken, "w_1", 0, "ok", "", ""); err != nil {
		t.Fatal(err)
	}
	// Kick sits in buffer unread.
	if !svc.TakeAssignKickForTest() {
		t.Fatal("expected unread kick in buffer after CommitResult under fifo_pull")
	}
	// Calling again without draining also never blocks.
	b := wakeClaim(t, svc, nil)
	if _, err := svc.CommitResult(ctx, b.JobID, b.AttemptID, b.LeaseToken, "w_1", 0, "ok", "", ""); err != nil {
		t.Fatal(err)
	}
	q := rrSubmit(t, svc, "echo")
	if _, err := svc.CancelJob(ctx, q.ID); err != nil {
		t.Fatal(err)
	}
	if !svc.TakeAssignKickForTest() {
		t.Fatal("expected unread kick coalesced in buffer")
	}
	if svc.TakeAssignKickForTest() {
		t.Fatal("expected buffer to be empty after single drain")
	}
}

// TestAuditRRWake_PollAfterCommitHits204With200msIdlePoll (Attack B.6): measures how often a
// worker polling immediately after CommitResult receives an empty poll (HTTP 204) before the kicked
// assignment pass reserves its next job, and how much the 200 ms IdlePollInterval limits throughput.
func TestAuditRRWake_PollAfterCommitHits204With200msIdlePoll(t *testing.T) {
	run := func(idlePoll time.Duration) (elapsed time.Duration, jobsPerSec float64, polls, emptyPolls int64) {
		clk := newMockClock(loopT0)
		repo := newLoopRepo(clk)
		settings := coordinator.AssignmentSettings{
			AcceptWindow: 10 * time.Second, Interval: time.Second, MaxLapses: 3,
			FallbackAge: time.Minute, BatchLimit: 50, MinYield: 10 * time.Millisecond,
		}
		svc := loopService(t, repo, clk, settings)
		const workers, jobs = 12, 120
		ids := make([]string, workers)
		for i := range ids {
			ids[i] = "w_" + string(rune('a'+i))
			loopWorker(t, svc, repo, ids[i], "echo")
		}
		submitted := make([]string, 0, jobs)
		for range jobs {
			submitted = append(submitted, rrSubmit(t, svc, "echo").ID)
		}

		runCtx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		go func() { defer close(done); svc.StartAssignmentLoop(runCtx) }()
		defer func() { cancel(); <-done }()

		var totalPolls, total204 atomic.Int64
		start := time.Now()
		for _, id := range ids {
			go func(id string) {
				ctx := context.Background()
				for runCtx.Err() == nil {
					totalPolls.Add(1)
					a, err := svc.PollWork(ctx, id)
					if err != nil || a == nil {
						if err != nil && !errors.Is(err, domain.ErrNoWorkersAvailable) && !errors.Is(err, domain.ErrNoQueuedJobs) {
							return
						}
						total204.Add(1)
						select {
						case <-runCtx.Done():
							return
						case <-time.After(idlePoll):
						}
						continue
					}
					time.Sleep(50 * time.Millisecond)
					if _, err := svc.CommitResult(ctx, a.JobID, a.AttemptID, a.LeaseToken, id, 0, "ok", "", ""); err != nil {
						return
					}
				}
			}(id)
		}

		deadline := time.Now().Add(15 * time.Second)
		for time.Now().Before(deadline) {
			doneCount := 0
			for _, id := range submitted {
				if getJob(t, repo, id).State == domain.StateSucceeded {
					doneCount++
				}
			}
			if doneCount == jobs {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		elapsed = time.Since(start)
		cancel()
		<-done
		return elapsed, float64(jobs) / elapsed.Seconds(), totalPolls.Load(), total204.Load()
	}

	e200, jps200, p200, empty200 := run(200 * time.Millisecond)
	e5, jps5, p5, empty5 := run(5 * time.Millisecond)
	t.Logf("idlePoll=200ms: elapsed=%v jobs/s=%.1f polls=%d empty(204)=%d (%.1f%%)", e200, jps200, p200, empty200, 100*float64(empty200)/float64(p200))
	t.Logf("idlePoll=5ms:   elapsed=%v jobs/s=%.1f polls=%d empty(204)=%d (%.1f%%)", e5, jps5, p5, empty5, 100*float64(empty5)/float64(p5))
	if empty200 == 0 {
		t.Fatal("expected some empty polls (204) after CommitResult before the kicked pass reserved")
	}
	if jps5 <= jps200 {
		t.Fatalf("expected 5ms idlePoll (%.1f jobs/s) to be faster than 200ms idlePoll (%.1f jobs/s)", jps5, jps200)
	}
}
