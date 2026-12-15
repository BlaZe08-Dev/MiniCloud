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
)

// retentionRepo records the retention deletes on top of sweepFakeRepo.
type retentionRepo struct {
	*sweepFakeRepo
	mu        sync.Mutex
	deletes   [][2]any // retention, limit
	deleteErr error
}

func (r *retentionRepo) DeleteExpiredAuditEvents(ctx context.Context, retention time.Duration, limit int) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deletes = append(r.deletes, [2]any{retention, limit})
	return 3, r.deleteErr
}

func (r *retentionRepo) calls() [][2]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][2]any(nil), r.deletes...)
}

// TestCoordinator_LeaseSweeper_AuditRetentionStep (ADR-0025 Section 9.2, OD-44 C): with retention 0
// (the default) a tick never deletes audit events; with retention set, every successful tick deletes
// one batch of at most AuditRetentionBatch, after the lease sweep; a failed delete does not fail the
// tick (the lease sweep already ran) and is retried on the next tick; a failed lease sweep skips it.
func TestCoordinator_LeaseSweeper_AuditRetentionStep(t *testing.T) {
	repo := &retentionRepo{sweepFakeRepo: newSweepFakeRepo()}
	svc := coordinator.NewService(repo, scheduler.NewRoundRobinScheduler(), executor.NewRegistry(), 10*time.Second)
	sw := svc.NewLeaseSweeper(sweepInterval)
	tick := func(at time.Duration, sweepErr error) error {
		repo.set(sweepBase.Add(at), nil, sweepErr, domain.SweepResult{})
		return sw.Tick(context.Background())
	}

	for i := range 3 {
		if err := tick(time.Duration(i)*sweepInterval, nil); err != nil {
			t.Fatal(err)
		}
	}
	if got := repo.calls(); len(got) != 0 || repo.sweepCalls() != 3 {
		t.Fatalf("retention 0: %d deletes (want 0), %d lease sweeps (want 3)", len(got), repo.sweepCalls())
	}

	svc.SetAuditRetention(48 * time.Hour)
	if err := tick(3*sweepInterval, nil); err != nil {
		t.Fatal(err)
	}
	if got := repo.calls(); len(got) != 1 || got[0] != [2]any{48 * time.Hour, coordinator.AuditRetentionBatch} {
		t.Fatalf("retention 48h: deletes %v, want one of (48h, %d)", got, coordinator.AuditRetentionBatch)
	}
	if coordinator.AuditRetentionBatch != 1000 {
		t.Fatalf("AuditRetentionBatch = %d, want the ADR placeholder 1000", coordinator.AuditRetentionBatch)
	}

	repo.mu.Lock()
	repo.deleteErr = errors.New("dial tcp: connection refused")
	repo.mu.Unlock()
	if err := tick(4*sweepInterval, nil); err != nil {
		t.Fatalf("a failed retention delete failed the tick: %v", err)
	}
	if got := len(repo.calls()); got != 2 {
		t.Fatalf("deletes after a failed one: %d, want 2", got)
	}
	repo.mu.Lock()
	repo.deleteErr = nil
	repo.mu.Unlock()
	if err := tick(5*sweepInterval, nil); err != nil || len(repo.calls()) != 3 {
		t.Fatalf("retry on the next tick: %v, %d deletes", err, len(repo.calls()))
	}

	if err := tick(6*sweepInterval, errDBDown); err == nil {
		t.Fatal("failed lease sweep: tick succeeded")
	}
	if got := len(repo.calls()); got != 3 {
		t.Fatalf("a failed lease sweep still ran the retention delete (%d deletes)", got)
	}
}
