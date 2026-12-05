package coordinator_test

import (
	"context"
	"testing"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/coordinator"
	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// The two unplaceable steps in the sweeper tick (ADR-0023 slice V2-3c, Section 6.1.4): skipped while
// grace suppresses sweeping, run after SweepExpiredLeases otherwise, and an error in either step is
// logged without failing the tick (so it never opens the outage grace window).

type unplaceableFakeRepo struct {
	*sweepFakeRepo
	stepErr      error
	marks, fails int
	params       []storage.UnplaceableParams
	sweepsAtMark int
}

func (r *unplaceableFakeRepo) MarkUnplaceable(ctx context.Context, p storage.UnplaceableParams) (storage.UnplaceableResult, error) {
	r.marks++
	r.params = append(r.params, p)
	r.sweepsAtMark = r.sweepCalls()
	return storage.UnplaceableResult{}, r.stepErr
}

func (r *unplaceableFakeRepo) FailUnplaceable(ctx context.Context, p storage.UnplaceableParams) (storage.UnplaceableResult, error) {
	r.fails++
	return storage.UnplaceableResult{}, r.stepErr
}

func newUnplaceableSweeper(t *testing.T, startupGrace time.Duration) (*unplaceableFakeRepo, *coordinator.LeaseSweeper) {
	t.Helper()
	repo := &unplaceableFakeRepo{sweepFakeRepo: newSweepFakeRepo()}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	svc.SetGracePeriods(startupGrace, sweepWindow)
	svc.SetPlacementSettings(domain.MemoryHeadroom{Configured: true, MinFreeReserveMB: 1024}, time.Minute, 7*time.Minute)
	return repo, svc.NewLeaseSweeper(sweepInterval)
}

func TestCoordinator_LeaseSweeper_UnplaceableStepsSkippedUnderGrace(t *testing.T) {
	repo, sw := newUnplaceableSweeper(t, 30*time.Second)
	repo.set(sweepBase, nil, nil, domain.SweepResult{})
	if err := sw.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if repo.marks != 0 || repo.fails != 0 {
		t.Fatalf("steps ran under startup grace: marks %d fails %d", repo.marks, repo.fails)
	}
	// Tick every interval (a longer gap would open the outage window) until startup grace ends.
	for at := sweepInterval; at < 30*time.Second; at += sweepInterval {
		repo.set(sweepBase.Add(at), nil, nil, domain.SweepResult{})
		if err := sw.Tick(context.Background()); err != nil {
			t.Fatalf("tick: %v", err)
		}
	}
	if repo.marks != 0 || repo.fails != 0 {
		t.Fatalf("steps ran under startup grace: marks %d fails %d", repo.marks, repo.fails)
	}
	repo.set(sweepBase.Add(30*time.Second), nil, nil, domain.SweepResult{})
	if err := sw.Tick(context.Background()); err != nil {
		t.Fatalf("tick: %v", err)
	}
	if repo.marks != 1 || repo.fails != 1 {
		t.Fatalf("steps after grace: marks %d fails %d, want 1 and 1", repo.marks, repo.fails)
	}
	if repo.sweepsAtMark != 7 {
		t.Fatalf("marking ran before SweepExpiredLeases (%d sweeps at mark)", repo.sweepsAtMark)
	}
	p := repo.params[0]
	if p.Timeout != 7*time.Minute || p.WorkerTimeout != 10*time.Second || p.Limit != domain.DefaultSweepBatchSize || p.Memory.MinFreeReserveMB != 1024 {
		t.Fatalf("step params %+v", p)
	}
}

func TestCoordinator_LeaseSweeper_UnplaceableStepErrorDoesNotFailTick(t *testing.T) {
	repo, sw := newUnplaceableSweeper(t, 0)
	repo.stepErr = errDBDown
	for i, at := range []time.Duration{0, sweepInterval, 2 * sweepInterval} {
		repo.set(sweepBase.Add(at), nil, nil, domain.SweepResult{})
		if err := sw.Tick(context.Background()); err != nil {
			t.Fatalf("tick %d failed on a step error: %v", i, err)
		}
	}
	if repo.marks != 3 || repo.fails != 3 {
		t.Fatalf("marks %d fails %d, want 3 and 3 (an error in step 1 does not skip step 2)", repo.marks, repo.fails)
	}
	if g := repo.lastGrace(t); !g.OutageWindowUntil.IsZero() {
		t.Fatalf("a step error opened the outage window: %+v", g)
	}
}
