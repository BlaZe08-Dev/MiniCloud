package coordinator

import (
	"context"
	"errors"
	"fmt"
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

// SetMaxDeclines sets the decline cap (MINICLOUD_PLACEMENT_MAX_DECLINES, ADR-0023 Section 10): the
// decline that reaches it fails the job. A value outside MinMaxDeclines..MaxMaxDeclines is refused and
// the current cap stays.
func (s *Service) SetMaxDeclines(n int) error {
	if n < domain.MinMaxDeclines || n > domain.MaxMaxDeclines {
		return fmt.Errorf("%w: max declines must be between %d and %d (got %d)", domain.ErrInvalidRequest, domain.MinMaxDeclines, domain.MaxMaxDeclines, n)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.maxDeclines = n
	return nil
}

// UnplaceableTimeout is the placement time limit in force now (0: none); the job view derives fails_at.
func (s *Service) UnplaceableTimeout() time.Duration {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unplaceableTimeout
}

// DeclineAttempt hands a claimed attempt back (ADR-0023 Section 7.1). It copies the cap and the
// cool-down under s.mu, releases the lock and calls the repository, like RenewLease: no service-wide
// lock is held across the repository call. The repository decides every rejection under its row
// locks; the service logs it with the job and attempt id, never the lease token.
func (s *Service) DeclineAttempt(ctx context.Context, jobID, attemptID, leaseToken, workerID string, reason domain.DeclineReason) (*domain.Job, error) {
	s.mu.Lock()
	p := storage.DeclineParams{MaxDeclines: s.maxDeclines, Cooldown: s.placementCooldown}
	s.mu.Unlock()
	job, err := s.repo.DeclineAttempt(ctx, jobID, attemptID, leaseToken, workerID, reason, p)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrJobAlreadyTerminal), errors.Is(err, domain.ErrLeaseExpired), errors.Is(err, domain.ErrStaleAttempt),
			errors.Is(err, domain.ErrWorkerMismatch), errors.Is(err, domain.ErrDeclineNotAllowed):
			slog.Warn("decline rejected", "job_id", jobID, "attempt_id", attemptID, "reporting_worker", workerID, "reason", err.Error())
		}
		return nil, err
	}
	slog.Info("attempt declined", "job_id", job.ID, "attempt_id", attemptID, "worker_id", workerID, "decline_reason", string(reason), "job_state", job.State)
	return job, nil
}

// assignmentLocked builds the WorkAssignment of a claim for both dispatch policies, so they cannot
// drift. A job with memory_mb also carries requirements and resource_check, read from the node of the
// claimed attempt and the same ReserveMB admission uses (ADR-0023 Section 7.5). If the node cannot be
// read or has no memory total after the claim committed, it returns the error: the attempt is claimed
// but never delivered and the lease sweeper reclaims it like any lost response. The caller holds s.mu.
func (s *Service) assignmentLocked(ctx context.Context, job *domain.Job, attempt *domain.Attempt, policy, fallbackReason string) (*WorkAssignment, error) {
	a := &WorkAssignment{
		JobID:          job.ID,
		AttemptID:      attempt.ID,
		AttemptNo:      attempt.AttemptNo,
		LeaseToken:     attempt.LeaseToken,
		TaskType:       job.TaskType,
		Payload:        job.Payload,
		TimeoutSeconds: job.TimeoutSeconds,

		LeaseExpiresAt:       attempt.LeaseExpiresAt,
		LeaseDurationSeconds: int(s.leaseDuration / time.Second),
		Policy:               policy,
		FallbackReason:       fallbackReason,
	}
	if job.Requirements == nil || job.Requirements.MemoryMB == nil {
		return a, nil
	}
	if attempt.NodeID == nil {
		return nil, errors.New("claimed attempt of a memory job has no node")
	}
	node, err := s.repo.GetNode(ctx, *attempt.NodeID)
	if errors.Is(err, domain.ErrNodeNotFound) {
		// Not wrapped: a worker polling must not see 404 NODE_NOT_FOUND for a node it never named.
		return nil, errors.New("node of claimed attempt no longer exists")
	}
	if err != nil {
		return nil, fmt.Errorf("read node of claimed attempt: %w", err)
	}
	if node.Hardware == nil || node.Hardware.MemoryTotalBytes == nil {
		return nil, errors.New("node of claimed attempt reports no memory total")
	}
	req := *job.Requirements
	a.Requirements = &req
	a.ResourceCheck = &ResourceCheck{
		MemoryReserveMB:     s.placementMemory.ReserveMB(*node.Hardware.MemoryTotalBytes),
		TelemetryIntervalMS: node.TelemetryIntervalMS,
	}
	return a, nil
}
