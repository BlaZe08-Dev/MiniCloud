package coordinator_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// RR-WAKE: every path that frees a worker slot wakes the assignment loop with the same
// non-blocking kick as a submit, so round_robin does not wait for the interval ticker.

// wakeNoBlock runs act with a kick already pending and fails if it does not return: a full buffer
// must never block a slot-freeing path.
func wakeNoBlock(t *testing.T, svc *coordinator.Service, act func() error) {
	t.Helper()
	svc.FillAssignKickForTest()
	done := make(chan error, 1)
	go func() { done <- act() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("slot-freeing call with a full kick buffer: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("slot-freeing call blocked on a full kick buffer")
	}
}

// wakeKicks runs act with no kick pending and reports whether it left one.
func wakeKicks(t *testing.T, svc *coordinator.Service, act func() error, wantErr bool) bool {
	t.Helper()
	svc.TakeAssignKickForTest()
	if err := act(); (err != nil) != wantErr {
		t.Fatalf("call error = %v, want error %v", err, wantErr)
	}
	return svc.TakeAssignKickForTest()
}

// wakeClaim submits a job and claims it for w_1 (fifo_pull dispatch), then drains the submit kick.
func wakeClaim(t *testing.T, svc *coordinator.Service, req *domain.Requirements) *coordinator.WorkAssignment {
	t.Helper()
	ctx := context.Background()
	if _, err := svc.SubmitJobWithRequirements(ctx, "echo", []byte(`{}`), 30, 3, req); err != nil {
		t.Fatalf("SubmitJob: %v", err)
	}
	a, err := svc.PollWork(ctx, "w_1")
	if err != nil || a == nil {
		t.Fatalf("PollWork: %v %v", a, err)
	}
	svc.TakeAssignKickForTest()
	return a
}

func wakeService(t *testing.T) *coordinator.Service {
	t.Helper()
	svc := coordinator.NewService(storage.NewInMemoryRepository(), scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), rrTimeout)
	rrHeartbeat(t, svc, "w_1", "echo")
	return svc
}

func TestRRWake_CommitResultKicks(t *testing.T) {
	svc := wakeService(t)
	ctx := context.Background()
	a := wakeClaim(t, svc, nil)
	// A rejected commit frees nothing and must not kick (catches a kick sent before the commit).
	if wakeKicks(t, svc, func() error {
		_, err := svc.CommitResult(ctx, a.JobID, a.AttemptID, "wrong-token", "w_1", 0, "ok", "", "")
		return err
	}, true) {
		t.Fatal("a rejected commit sent a kick")
	}
	if !wakeKicks(t, svc, func() error {
		_, err := svc.CommitResult(ctx, a.JobID, a.AttemptID, a.LeaseToken, "w_1", 0, "ok", "", "")
		return err
	}, false) {
		t.Fatal("a committed result sent no kick")
	}
	b := wakeClaim(t, svc, nil)
	wakeNoBlock(t, svc, func() error {
		_, err := svc.CommitResult(ctx, b.JobID, b.AttemptID, b.LeaseToken, "w_1", 1, "", "boom", "PERMANENT")
		return err
	})
}

func TestRRWake_CancelKicksOnlyWhenSlotFrees(t *testing.T) {
	svc := wakeService(t)
	ctx := context.Background()
	// A RUNNING job only becomes CANCEL_REQUESTED: its slot is still held.
	a := wakeClaim(t, svc, nil)
	if wakeKicks(t, svc, func() error { _, err := svc.CancelJob(ctx, a.JobID); return err }, false) {
		t.Fatal("cancel of a running job sent a kick before the slot freed")
	}
	// A queued job is cancelled at once and drops any reservation.
	q := rrSubmit(t, svc, "echo")
	if !wakeKicks(t, svc, func() error { _, err := svc.CancelJob(ctx, q.ID); return err }, false) {
		t.Fatal("cancel of a queued job sent no kick")
	}
	q2 := rrSubmit(t, svc, "echo")
	wakeNoBlock(t, svc, func() error { _, err := svc.CancelJob(ctx, q2.ID); return err })
	// The CANCEL_REQUESTED job's slot frees on the worker's commit, which kicks.
	if !wakeKicks(t, svc, func() error {
		_, err := svc.CommitResult(ctx, a.JobID, a.AttemptID, a.LeaseToken, "w_1", 0, "ok", "", "")
		return err
	}, false) {
		t.Fatal("the commit that ended a cancel-requested attempt sent no kick")
	}
}

func TestRRWake_DeclineKicks(t *testing.T) {
	repo := storage.NewInMemoryRepository()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, time.Hour)
	ctx := context.Background()
	n1 := "00000000-0000-4000-8000-000000000001"
	mem := int64(8589934592)
	if _, err := repo.RegisterNode(ctx, domain.NodeRegistration{
		NodeID: n1, DisplayName: "n1", ContractVersion: 1, AgentVersion: "1",
		Hardware: domain.NodeHardware{OS: "linux", Arch: "amd64", MemoryTotalBytes: &mem},
	}, domain.HardwareChangePolicy{MaxChanges: 10, Window: time.Minute}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	avail := int64(6442450944)
	if err := repo.RecordNodeTelemetry(ctx, n1, domain.NodeTelemetryReport{
		ContractVersion: 1, SessionID: "00000000-0000-4000-8000-0000000000a1", Seq: 1,
		NodeTelemetry: domain.NodeTelemetry{MemoryAvailableBytes: &avail},
	}, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := svc.RegisterWorker(ctx, &domain.Worker{
		ID: "w_1", Version: "1", TotalSlots: 8, SupportedTasks: []string{"echo"}, NodeID: &n1, ChecksResources: true,
	}); err != nil {
		t.Fatal(err)
	}
	reqMem := int64(256)
	req := &domain.Requirements{MemoryMB: &reqMem}

	a := wakeClaim(t, svc, req)
	if wakeKicks(t, svc, func() error {
		_, err := svc.DeclineAttempt(ctx, a.JobID, a.AttemptID, "wrong-token", "w_1", domain.DeclineMemory)
		return err
	}, true) {
		t.Fatal("a rejected decline sent a kick")
	}
	if !wakeKicks(t, svc, func() error {
		_, err := svc.DeclineAttempt(ctx, a.JobID, a.AttemptID, a.LeaseToken, "w_1", domain.DeclineMemory)
		return err
	}, false) {
		t.Fatal("an accepted decline sent no kick")
	}
	b := wakeClaim(t, svc, req)
	wakeNoBlock(t, svc, func() error {
		_, err := svc.DeclineAttempt(ctx, b.JobID, b.AttemptID, b.LeaseToken, "w_1", domain.DeclineMemory)
		return err
	})
}

func TestRRWake_SweptLeaseKicks(t *testing.T) {
	repo := newSweepFakeRepo()
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetGracePeriods(0, sweepWindow)
	sw := svc.NewLeaseSweeper(sweepInterval)
	ctx := context.Background()
	swept := domain.SweepResult{Candidates: 1, Swept: []domain.SweepOutcome{{JobID: "job_1", AttemptID: "att_1"}}}

	tick := func(at time.Duration, sweepErr error, res domain.SweepResult) func() error {
		return func() error { repo.set(sweepBase.Add(at), nil, sweepErr, res); return sw.Tick(ctx) }
	}
	if wakeKicks(t, svc, tick(0, nil, domain.SweepResult{Candidates: 1, SkippedChanged: 1}), false) {
		t.Fatal("a tick that swept nothing sent a kick")
	}
	if wakeKicks(t, svc, tick(sweepInterval, errDBDown, swept), true) {
		t.Fatal("a failed tick sent a kick")
	}
	if !wakeKicks(t, svc, tick(2*sweepInterval, nil, swept), false) {
		t.Fatal("a tick that swept an expired lease sent no kick")
	}
	wakeNoBlock(t, svc, tick(3*sweepInterval, nil, swept))
}

// Coalescing: any number of slot-freeing kicks while no pass reads them leave one pending kick, so
// the loop runs its start round plus exactly one extra round, then waits for the 10 s ticker.
func TestRRWake_BurstCoalescesToOnePass(t *testing.T) {
	clk := newMockClock(loopT0)
	repo := newLoopRepo(clk)
	settings := coordinator.AssignmentSettings{
		AcceptWindow: 10 * time.Second, Interval: 10 * time.Second, MaxLapses: 3,
		FallbackAge: time.Minute, BatchLimit: 50, MinYield: 10 * time.Millisecond,
	}
	svc := loopService(t, repo, clk, settings)
	rrHeartbeatDeclared(t, svc, "w_1", 64, "echo")
	ctx := context.Background()
	const n = 40
	var claims []*coordinator.WorkAssignment
	for range n {
		rrSubmit(t, svc, "echo")
	}
	// No loop runs yet: fifo_pull dispatch claims the jobs, so the burst below is commits alone.
	if err := svc.SetDispatchPolicy(domain.DispatchPolicyFifoPull); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		a, err := svc.PollWork(ctx, "w_1")
		if err != nil {
			t.Fatalf("PollWork %d: %v", i, err)
		}
		claims = append(claims, a)
	}
	svc.TakeAssignKickForTest()
	for _, a := range claims {
		if _, err := svc.CommitResult(ctx, a.JobID, a.AttemptID, a.LeaseToken, "w_1", 0, "ok", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := svc.SetDispatchPolicy(domain.DispatchPolicyRoundRobin); err != nil {
		t.Fatal(err)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); svc.StartAssignmentLoop(runCtx) }()
	defer func() { cancel(); <-done }()
	waitFor(t, "the start round and the kicked round", func() bool { return repo.passes() >= 2 })
	time.Sleep(300 * time.Millisecond)
	if got := repo.passes(); got != 2 {
		t.Fatalf("%d commits in a burst ran %d passes, want 2 (start round + one coalesced kick)", n, got)
	}
}

// Behaviour: round_robin with 12 one-slot workers and short jobs drains the queue without the
// ticker. The interval is 10 s and the clock is frozen (no lapse, no age fallback), so before
// RR-WAKE the 48 jobs took four ticker intervals; now each commit wakes the loop.
func TestRRWake_RoundRobinDrainsWithoutTicker(t *testing.T) {
	clk := newMockClock(loopT0)
	repo := newLoopRepo(clk)
	settings := coordinator.AssignmentSettings{
		AcceptWindow: 10 * time.Second, Interval: 10 * time.Second, MaxLapses: 3,
		FallbackAge: time.Minute, BatchLimit: 50, MinYield: 10 * time.Millisecond,
	}
	svc := loopService(t, repo, clk, settings)
	const workers, jobs = 12, 48
	ids := make([]string, workers)
	for i := range ids {
		ids[i] = "w_" + string(rune('a'+i))
		loopWorker(t, svc, repo, ids[i], "echo")
	}
	var submitted []string
	for range jobs {
		submitted = append(submitted, rrSubmit(t, svc, "echo").ID)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); svc.StartAssignmentLoop(runCtx) }()
	defer func() { cancel(); <-done }()

	start := time.Now()
	var wg sync.WaitGroup
	for _, id := range ids {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			ctx := context.Background()
			for runCtx.Err() == nil {
				a, err := svc.PollWork(ctx, id)
				if err != nil || a == nil {
					if err != nil && !errors.Is(err, domain.ErrNoWorkersAvailable) && !errors.Is(err, domain.ErrNoQueuedJobs) {
						t.Errorf("PollWork(%s): %v", id, err)
						return
					}
					time.Sleep(2 * time.Millisecond)
					continue
				}
				if _, err := svc.CommitResult(ctx, a.JobID, a.AttemptID, a.LeaseToken, id, 0, "ok", "", ""); err != nil {
					t.Errorf("CommitResult: %v", err)
					return
				}
			}
		}(id)
	}
	allDone := func() bool {
		for _, id := range submitted {
			if getJob(t, repo, id).State != domain.StateSucceeded {
				return false
			}
		}
		return true
	}
	deadline := time.Now().Add(5 * time.Second)
	for !allDone() && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	elapsed := time.Since(start)
	cancel()
	wg.Wait()
	if !allDone() {
		t.Fatalf("queue not drained after %v with a 10 s interval: the loop waited for the ticker", elapsed)
	}
	t.Logf("%d jobs on %d one-slot workers drained in %v (interval %v)", jobs, workers, elapsed, settings.Interval)
}

// wakeUnplaceableRepo is the sweeper fake with the unplaceable steps of ADR-0023 Section 6.1.4.
type wakeUnplaceableRepo struct {
	*sweepFakeRepo
	mu      sync.Mutex
	failed  int
	failErr error
}

func (r *wakeUnplaceableRepo) MarkUnplaceable(context.Context, storage.UnplaceableParams) (storage.UnplaceableResult, error) {
	return storage.UnplaceableResult{}, nil
}

func (r *wakeUnplaceableRepo) FailUnplaceable(context.Context, storage.UnplaceableParams) (storage.UnplaceableResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return storage.UnplaceableResult{Failed: r.failed}, r.failErr
}

func (r *wakeUnplaceableRepo) setFail(n int, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.failed, r.failErr = n, err
}

// A job failed at the placement time limit drops its reservation: the tick kicks, but only when
// FailUnplaceable succeeded and failed at least one job.
func TestRRWake_UnplaceableFailKicks(t *testing.T) {
	repo := &wakeUnplaceableRepo{sweepFakeRepo: newSweepFakeRepo()}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetGracePeriods(0, sweepWindow)
	sw := svc.NewLeaseSweeper(sweepInterval)
	ctx := context.Background()
	tick := func(at time.Duration, failed int, failErr error) func() error {
		return func() error {
			repo.set(sweepBase.Add(at), nil, nil, domain.SweepResult{})
			repo.setFail(failed, failErr)
			return sw.Tick(ctx)
		}
	}
	if wakeKicks(t, svc, tick(0, 0, nil), false) {
		t.Fatal("a tick that failed no job sent a kick")
	}
	if wakeKicks(t, svc, tick(sweepInterval, 1, errDBDown), false) {
		t.Fatal("a failed FailUnplaceable call sent a kick")
	}
	if !wakeKicks(t, svc, tick(2*sweepInterval, 1, nil), false) {
		t.Fatal("a job failed at the placement time limit sent no kick")
	}
	wakeNoBlock(t, svc, tick(3*sweepInterval, 1, nil))
}
