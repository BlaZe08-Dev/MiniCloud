package storage

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

const (
	// assignmentPollWriteThrottle is the minimum gap between two writes of a worker's poll
	// freshness (ADR-0017 Section 2.2): a write happens only when last_poll_at is older than this.
	assignmentPollWriteThrottle = time.Second

	// assignmentEventCandidateCap caps the candidate IDs in a JOB_ASSIGNED payload (ADR-0017
	// Section 2.1, INV-18). It is a constant, not configuration.
	assignmentEventCandidateCap = 10
)

// touchPollLocked records a poll of a HEALTHY worker, throttled (ADR-0017 Section 2.2). The caller
// holds r.mu for writing.
func (r *InMemoryRepository) touchPollLocked(w *domain.Worker, now time.Time) {
	if w.LastPollAt == nil || w.LastPollAt.Before(now.Add(-assignmentPollWriteThrottle)) {
		at := now
		w.LastPollAt = &at
	}
}

// activeAttemptsLocked counts a worker's PENDING and RUNNING attempts. Caller holds r.mu.
func (r *InMemoryRepository) activeAttemptsLocked(workerID string) int {
	n := 0
	for _, att := range r.attempts {
		if att.WorkerID == workerID && (att.State == domain.AttemptRunning || att.State == domain.AttemptPending) {
			n++
		}
	}
	return n
}

// liveReservationsLocked counts the jobs holding an unexpired reservation to the worker. An
// expired reservation does not count (ADR-0020 Section 2.1). Caller holds r.mu.
func (r *InMemoryRepository) liveReservationsLocked(workerID string, now time.Time) int {
	n := 0
	for _, j := range r.jobs {
		if j.AssignedWorkerID != nil && *j.AssignedWorkerID == workerID && j.AssignmentExpiresAt != nil && j.AssignmentExpiresAt.After(now) {
			n++
		}
	}
	return n
}

// eligibleWorkersLocked returns the IDs eligible for a reservation of taskType, sorted (ADR-0017
// Section 2.2). Caller holds r.mu.
func (r *InMemoryRepository) eligibleWorkersLocked(taskType string, now time.Time, p AssignParams) []string {
	var ids []string
	for id, w := range r.workers {
		if w.Status != domain.WorkerStatusHealthy || !w.SupportsTask(taskType) {
			continue
		}
		if !w.LastHeartbeatAt.After(now.Add(-p.WorkerTimeout)) {
			continue
		}
		if w.LastPollAt == nil || !w.LastPollAt.After(now.Add(-p.AcceptWindow)) {
			continue
		}
		// Real slots (ADR-0020 Section 2.1): active + live reservations below the assignable slots,
		// and at most MaxReservationsPerWorker reservations. Recounted per decision, so a
		// reservation made earlier in this pass counts.
		if r.computeAvailableSlotsLocked(id, w.TotalSlots) <= 0 {
			continue
		}
		assignable := domain.AssignableSlots(w.ExecutesConcurrently, w.TotalSlots)
		if !domain.CanReserve(assignable, r.activeAttemptsLocked(id), r.liveReservationsLocked(id, now)) {
			continue
		}
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// dispatchableSince is GREATEST(created_at, COALESCE(not_before, created_at)) (ADR-0017
// Section 3.2). It needs no column.
func dispatchableSince(j *domain.Job) time.Time {
	since := j.CreatedAt
	if j.NotBefore != nil && j.NotBefore.After(since) {
		since = *j.NotBefore
	}
	return since
}

// RecordPoll writes a poll freshness for a HEALTHY worker (ADR-0017 Section 2.2).
func (r *InMemoryRepository) RecordPoll(ctx context.Context, workerID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	w, exists := r.workers[workerID]
	if !exists {
		return domain.ErrWorkerNotFound
	}
	if w.Status != domain.WorkerStatusHealthy {
		return domain.ErrWorkerUnhealthy
	}
	r.touchPollLocked(w, r.clock.Now())
	return nil
}

// AssignQueuedJobs runs one assignment pass (ADR-0017 Section 2.1). It is one unit under r.mu:
// revoke, then reserve per task type in FIFO order, then the cursors and the pass heartbeat.
func (r *InMemoryRepository) AssignQueuedJobs(ctx context.Context, p AssignParams) (AssignResult, error) {
	if !r.passMu.TryLock() {
		return AssignResult{Skipped: true}, nil
	}
	defer r.passMu.Unlock()

	r.mu.Lock()
	defer r.mu.Unlock()

	now := r.clock.Now()
	res := AssignResult{CandidatesRead: make(map[string]int)}

	// 1. Revoke: at most BatchLimit reservations per pass (ADR-0017 D14).
	examined := 0
	for _, id := range r.jobOrder {
		if examined >= p.BatchLimit {
			break
		}
		j := r.jobs[id]
		if j == nil || j.AssignedWorkerID == nil {
			continue
		}
		holder := *j.AssignedWorkerID
		// Revoked without a lapse: the worker is not HEALTHY, or no longer lists the job's task
		// (ADR-0026 Section 8a.5).
		reason := ""
		if w := r.workers[holder]; w == nil || w.Status != domain.WorkerStatusHealthy {
			reason = "worker_unhealthy"
		} else if !w.SupportsTask(j.TaskType) {
			reason = "task_withdrawn"
		}
		if reason != "" {
			j.ClearAssignment()
			r.recordEventLocked(&domain.JobEvent{
				JobID:     j.ID,
				EventType: domain.JobEventAssignmentRevoked,
				CreatedAt: now,
				Details:   map[string]any{"worker_id": holder, "reason": reason},
			})
			res.Revoked++
			examined++
			continue
		}
		if j.AssignmentExpiresAt != nil && !j.AssignmentExpiresAt.After(now) {
			// Grace gates lapse counting, never revocation (ADR-0017 Section 4.4, INV-9).
			counted := LapseCounts(p, now)
			j.ClearAssignment()
			if counted {
				j.AssignmentLapses++
				res.Lapsed++
			} else {
				res.LapsedUncounted++
			}
			r.recordEventLocked(&domain.JobEvent{
				JobID:     j.ID,
				EventType: domain.JobEventAssignmentLapsed,
				CreatedAt: now,
				Details:   map[string]any{"worker_id": holder, "lapses": j.AssignmentLapses, "counted": counted},
			})
			examined++
		}
	}

	// 2. Reserve, per task type, in the order each type first appears among unassigned dispatchable
	// jobs. Candidates of one type are read at most BatchLimit at a time (ADR-0017 Section 2.1).
	var types []string
	seenType := make(map[string]bool)
	for _, id := range r.jobOrder {
		j := r.jobs[id]
		if j != nil && j.AssignedWorkerID == nil && r.isDispatchableLocked(j) && j.AssignmentLapses < p.MaxLapses && !seenType[j.TaskType] {
			seenType[j.TaskType] = true
			types = append(types, j.TaskType)
		}
	}
	for _, ty := range types {
		var candidates []*domain.Job
		for _, id := range r.jobOrder {
			if len(candidates) >= p.BatchLimit {
				break
			}
			j := r.jobs[id]
			// A job with requirements is a candidate only if holdable(j) (ADR-0023 Section 3.5, B').
			if j != nil && j.TaskType == ty && j.AssignedWorkerID == nil && r.isDispatchableLocked(j) && j.AssignmentLapses < p.MaxLapses &&
				r.holdableLocked(j, p.WorkerTimeout, p.Memory, now).Holdable {
				candidates = append(candidates, j)
			}
		}
		res.CandidatesRead[ty] = len(candidates)

		// reserve runs the per-candidate rules on j and reports whether it was reserved.
		reserve := func(j *domain.Job) bool {
			eligible := r.eligibleWorkersLocked(ty, now, p)
			if len(eligible) == 0 {
				return false
			}
			if !j.Requirements.IsEmpty() {
				// E(t, j): rules 1 to 6 per worker (ADR-0023 Section 6, AM-1). A refusal drops the
				// worker from this job only; an empty E(t, j) skips the job (AM-2).
				var admitted []string
				for _, id := range eligible {
					if r.admitLocked(j, r.workers[id], p.Memory, p.Cooldown, now) {
						admitted = append(admitted, id)
					}
				}
				if eligible = admitted; len(eligible) == 0 {
					return false
				}
			}
			before := r.cursors.Cursor(ty)
			selected, ok := r.cursors.Select(ty, eligible)
			if !ok {
				return false
			}
			holder := selected
			assignedAt := now
			expires := now.Add(p.AcceptWindow)
			j.AssignedWorkerID = &holder
			j.AssignedAt = &assignedAt
			j.AssignmentExpiresAt = &expires
			j.AssignedNodeID = r.placementNodeLocked(j, selected)
			markWaitingLocked(j, now)

			candidates := eligible
			if len(candidates) > assignmentEventCandidateCap {
				candidates = candidates[:assignmentEventCandidateCap]
			}
			r.recordEventLocked(&domain.JobEvent{
				JobID:     j.ID,
				EventType: domain.JobEventAssigned,
				CreatedAt: now,
				Details: map[string]any{
					"worker_id":       selected,
					"expires_at":      expires,
					"policy":          domain.DispatchPolicyRoundRobin,
					"task_type":       ty,
					"cursor_before":   before,
					"selected":        selected,
					"candidates":      append([]string(nil), candidates...),
					"candidate_count": len(eligible),
					"reason":          "round_robin",
				},
			})
			res.Reserved++
			return true
		}
		reservedBefore := res.Reserved
		for _, j := range candidates {
			reserve(j)
		}
		// The backfill read (V2-3g), as the PostgreSQL pass: a full window with no reservation is
		// followed by one read of jobs without requirements, the first that passes is reserved.
		if res.Reserved == reservedBefore && len(candidates) == p.BatchLimit {
			read := 0
			for _, id := range r.jobOrder {
				if read >= p.BatchLimit {
					break
				}
				j := r.jobs[id]
				if j != nil && j.TaskType == ty && j.AssignedWorkerID == nil && r.isDispatchableLocked(j) && j.AssignmentLapses < p.MaxLapses &&
					j.Requirements.IsEmpty() {
					read++
					if reserve(j) {
						break
					}
				}
			}
		}
	}

	// 3. Pass heartbeat, as the pass's last statement (ADR-0017 Section 3.2).
	r.passCompletedAt = now
	return res, nil
}

// ClaimForPoll claims a job for a poll by workerID (ADR-0017 Sections 3.2 and 3.5). The own
// reservation is tried first. The fallback arms are then tried in FIFO order: the lapse arm, and
// the age arm, which needs this poll's own failed refresh (opts.AgeArmOpen) and a silent pass.
func (r *InMemoryRepository) ClaimForPoll(ctx context.Context, workerID string, opts ClaimOptions) (*AssignedClaim, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	worker, exists := r.workers[workerID]
	if !exists {
		return nil, domain.ErrWorkerNotFound
	}
	if worker.Status != domain.WorkerStatusHealthy {
		return nil, domain.ErrWorkerUnhealthy
	}
	now := r.clock.Now()
	r.touchPollLocked(worker, now)
	if r.computeAvailableSlotsLocked(workerID, worker.TotalSlots) <= 0 {
		return nil, domain.ErrWorkerNoCapacity
	}

	// Own reservation first. It holds the capacity: no admission (ADR-0023 Section 5.4). A reservation
	// made against another node than the worker's current one is revoked (node_changed) and the poll
	// goes on to the fallback arms.
	for _, id := range r.jobOrder {
		j := r.jobs[id]
		if j == nil || !r.isDispatchableLocked(j) || !worker.SupportsTask(j.TaskType) {
			continue
		}
		if j.AssignedWorkerID != nil && *j.AssignedWorkerID == workerID && j.AssignmentExpiresAt != nil && j.AssignmentExpiresAt.After(now) {
			if !j.Requirements.IsEmpty() && j.AssignedNodeID != nil &&
				(worker.NodeID == nil || *worker.NodeID != *j.AssignedNodeID) {
				j.ClearAssignment()
				r.recordEventLocked(&domain.JobEvent{
					JobID:     j.ID,
					EventType: domain.JobEventAssignmentRevoked,
					CreatedAt: now,
					Details:   map[string]any{"worker_id": workerID, "reason": "node_changed"},
				})
				break
			}
			return r.claimLocked(j, workerID, domain.DispatchPolicyRoundRobin, "", now)
		}
	}

	// Fallback arms: the bounded, statically filtered scan with admission (ADR-0023 Section 3.6,
	// INV-14 as amended).
	silentBefore := now.Add(-opts.FallbackAge)
	passSilent := !r.passCompletedAt.After(silentBefore)
	fallbackReason := func(j *domain.Job) string {
		if j.AssignedWorkerID != nil && j.AssignmentExpiresAt != nil && j.AssignmentExpiresAt.After(now) {
			return "" // a live reservation belongs to its worker
		}
		if j.AssignmentLapses >= opts.MaxLapses {
			return domain.FallbackReasonLapses
		}
		if opts.AgeArmOpen && passSilent && !dispatchableSince(j).After(silentBefore) {
			return domain.FallbackReasonAge
		}
		return ""
	}
	j := r.claimScanLocked(worker, func(j *domain.Job) bool { return fallbackReason(j) != "" },
		opts.Memory, opts.Cooldown, opts.WorkerTimeout, opts.BatchLimit)
	if j == nil {
		return nil, domain.ErrNoQueuedJobs
	}
	// A fallback claim never makes active + live reservations exceed the assignable slots
	// (ADR-0020 Section 2.4).
	assignable := domain.AssignableSlots(worker.ExecutesConcurrently, worker.TotalSlots)
	if !domain.HasFallbackRoom(assignable, r.activeAttemptsLocked(workerID), r.liveReservationsLocked(workerID, now)) {
		return nil, domain.ErrWorkerNoCapacity
	}
	return r.claimLocked(j, workerID, domain.DispatchPolicyRoundRobinFallback, fallbackReason(j), now)
}

// claimScanLocked is the bounded claim scan of ADR-0023 Section 3.6: at most ClaimScanLimit(limit)
// dispatchable jobs the worker supports that the arm accepts and that are holdable, in FIFO order;
// the first that passes rules 0 to 6 for the worker is returned, nil if none does. Caller holds r.mu.
func (r *InMemoryRepository) claimScanLocked(worker *domain.Worker, arm func(*domain.Job) bool, mem domain.MemoryHeadroom, cooldown, workerTimeout time.Duration, limit int) *domain.Job {
	now := r.clock.Now()
	read := 0
	for _, id := range r.jobOrder {
		if read >= ClaimScanLimit(limit) {
			break
		}
		j := r.jobs[id]
		if j == nil || !r.isDispatchableLocked(j) || !worker.SupportsTask(j.TaskType) || !arm(j) ||
			!r.holdableLocked(j, workerTimeout, mem, now).Holdable {
			continue
		}
		read++
		if r.admitLocked(j, worker, mem, cooldown, now) {
			return j
		}
	}
	if read < ClaimScanLimit(limit) {
		return nil // a short window hid nothing
	}
	// The backfill read (V2-3g), as the PostgreSQL scan: jobs without requirements, same arm and order.
	read = 0
	for _, id := range r.jobOrder {
		if read >= ClaimScanLimit(limit) {
			break
		}
		j := r.jobs[id]
		if j == nil || !r.isDispatchableLocked(j) || !worker.SupportsTask(j.TaskType) || !arm(j) || !j.Requirements.IsEmpty() {
			continue
		}
		read++
		if r.admitLocked(j, worker, mem, cooldown, now) {
			return j
		}
	}
	return nil
}

// claimLocked moves a dispatchable job to RUNNING under r.mu, creating its attempt exactly as
// DispatchNextJob does, and clears the reservation and lapse count (ADR-0017 Section 1.3).
func (r *InMemoryRepository) claimLocked(j *domain.Job, workerID, policy, reason string, now time.Time) (*AssignedClaim, error) {
	fromState := j.State
	if err := j.TransitionTo(domain.StateRunning); err != nil {
		return nil, err
	}
	node := r.claimNodeLocked(j, workerID, policy == domain.DispatchPolicyRoundRobin)
	j.NotBefore = nil
	j.ClearAssignment()
	markClaimedLocked(j, now)
	j.AssignmentLapses = 0
	if reason != "" {
		fallback := reason
		j.AssignmentFallbackReason = &fallback
	}

	attemptNo := 0
	for _, att := range r.attempts {
		if att.JobID == j.ID && att.AttemptNo > attemptNo {
			attemptNo = att.AttemptNo
		}
	}
	attemptNo++

	r.idSeq++
	attemptID := fmt.Sprintf("att_%d_%s", r.idSeq, generateRandomHex(6))
	rawLeaseToken, err := domain.NewLeaseToken()
	if err != nil {
		return nil, fmt.Errorf("failed to generate secure lease token: %w", err)
	}
	stored := &domain.Attempt{
		ID:             attemptID,
		JobID:          j.ID,
		AttemptNo:      attemptNo,
		WorkerID:       workerID,
		LeaseTokenHash: domain.HashLeaseToken(rawLeaseToken),
		State:          domain.AttemptRunning,
		StartedAt:      now,
		LeaseExpiresAt: r.newLeaseExpiryLocked(),
		NodeID:         node,
		DemandMemoryMB: demandSnapshot(j),
	}
	r.attempts[attemptID] = stored
	j.CurrentAttemptID = attemptID
	j.UpdatedAt = now

	toState := domain.StateRunning
	details := map[string]any{
		"worker_id":  workerID,
		"attempt_no": attemptNo,
		"policy":     policy,
	}
	if reason != "" {
		details["fallback_reason"] = reason
	}
	r.recordEventLocked(&domain.JobEvent{
		JobID:     j.ID,
		AttemptID: &attemptID,
		EventType: domain.JobEventDispatched,
		FromState: &fromState,
		ToState:   &toState,
		CreatedAt: now,
		Details:   details,
	})

	retJob := *j
	retAttempt := *stored
	retAttempt.LeaseToken = rawLeaseToken
	return &AssignedClaim{Job: &retJob, Attempt: &retAttempt, Policy: policy, FallbackReason: reason}, nil
}

// AssignmentPassState returns the pass heartbeat (ADR-0017 Section 3.2).
func (r *InMemoryRepository) AssignmentPassState(ctx context.Context) (time.Time, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.passCompletedAt, nil
}

var _ AssignmentRepository = (*InMemoryRepository)(nil)
