package coordinator

import (
	"context"
	"log/slog"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/logsafe"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Placement settings of ADR-0023 slice V2-3c (decision D5). The pass and the round-robin claim get
// them per call (assignParamsLocked, the ClaimOptions of pollRoundRobinLocked), the sweeper steps in
// storage.UnplaceableParams, and SubmitJob and DispatchNextJob through the repository's
// storage.PlacementConfigurable, which pushPlacementLocked keeps in step with the same values.

// SetPlacementSettings sets the memory reserve (MINICLOUD_RESOURCE_MEMORY_*), the decline cool-down
// and the unplaceable time limit. internal/config validates them (ADR-0023 Section 10).
func (s *Service) SetPlacementSettings(mem domain.MemoryHeadroom, cooldown, unplaceableTimeout time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.placementMemory = mem
	s.placementCooldown = cooldown
	s.unplaceableTimeout = unplaceableTimeout
	s.pushPlacementLocked()
}

// pushPlacementLocked hands the repository the placement inputs of SubmitJob and DispatchNextJob.
// The caller holds s.mu, or is NewService before the service is shared.
func (s *Service) pushPlacementLocked() {
	if pc, ok := s.repo.(storage.PlacementConfigurable); ok {
		pc.SetPlacementSettings(storage.PlacementSettings{
			Memory:        s.placementMemory,
			Cooldown:      s.placementCooldown,
			WorkerTimeout: s.workerTimeout,
			BatchLimit:    s.assignment.BatchLimit,
		})
	}
}

// sweepUnplaceable runs the two unplaceable steps of a sweeper tick (ADR-0023 Section 6.1.4) after
// SweepExpiredLeases: skipped while grace suppresses sweeping (every heartbeat may be stale after a
// restart), and an error is logged and never fails the tick, so it cannot open the outage window.
func (s *Service) sweepUnplaceable(ctx context.Context, now time.Time, grace domain.SweepGraceState) {
	repo, ok := s.repo.(storage.UnplaceableRepository)
	if !ok || grace.Suppresses(now) {
		return
	}
	s.mu.Lock()
	p := storage.UnplaceableParams{Memory: s.placementMemory, WorkerTimeout: s.workerTimeout, Timeout: s.unplaceableTimeout, Limit: domain.DefaultSweepBatchSize}
	s.mu.Unlock()
	if res, err := repo.MarkUnplaceable(ctx, p); err != nil {
		slog.Warn("unplaceable sweep: marking failed", logsafe.Err(err))
	} else if res.Episodes > 0 || res.Cleared > 0 {
		slog.Info("unplaceable sweep: marked", "episodes", res.Episodes, "cleared", res.Cleared, "marked", res.Marked)
	}
	if res, err := repo.FailUnplaceable(ctx, p); err != nil {
		slog.Warn("unplaceable sweep: deadline step failed", logsafe.Err(err))
	} else if res.Failed > 0 {
		slog.Warn("unplaceable sweep: jobs failed at the placement time limit", "failed", res.Failed)
	}
}
