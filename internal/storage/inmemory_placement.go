package storage

import (
	"sort"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// In-memory admission and holdable of ADR-0023 slice V2-3c: the same Go functions as PostgreSQL
// (domain.Admit, domain.Holdable) on the same inputs, under the repository mutex, with the injected
// Clock standing in for database time. There are no row locks to order: r.mu serialises every path.

var _ PlacementConfigurable = (*InMemoryRepository)(nil)

// SetPlacementSettings sets the placement inputs of SubmitJob and DispatchNextJob.
func (r *InMemoryRepository) SetPlacementSettings(s PlacementSettings) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.placement = s
}

// nodeSnapshotLocked is NodeSnapshot without the lock. Caller holds r.mu.
func (r *InMemoryRepository) nodeSnapshotLocked(nodeID string, now time.Time) *domain.NodeSnapshot {
	n, ok := r.nodes[nodeID]
	if !ok {
		return nil
	}
	var active []domain.ActiveDemand
	for _, a := range r.attempts {
		if a.NodeID != nil && *a.NodeID == nodeID && a.DemandMemoryMB != nil &&
			(a.State == domain.AttemptPending || a.State == domain.AttemptRunning) {
			active = append(active, domain.ActiveDemand{MemoryMB: *a.DemandMemoryMB, StartedAt: a.StartedAt})
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].StartedAt.Before(active[j].StartedAt) })
	var reservations int64
	for _, j := range r.jobs {
		if j.AssignedNodeID != nil && *j.AssignedNodeID == nodeID && j.AssignedWorkerID != nil &&
			j.AssignmentExpiresAt != nil && j.AssignmentExpiresAt.After(now) {
			reservations += j.Requirements.DemandMB()
		}
	}
	return r.nodeViewLocked(n, nil, now).Snapshot(active, reservations)
}

// declinesLocked returns the DECLINED attempts of a job (rule 6 input). Caller holds r.mu.
func (r *InMemoryRepository) declinesLocked(jobID string) []domain.DeclineRecord {
	var out []domain.DeclineRecord
	for _, a := range r.attempts {
		if a.JobID != jobID || a.State != domain.AttemptDeclined || a.FinishedAt == nil || a.DeclineReason == nil {
			continue
		}
		d := domain.DeclineRecord{WorkerID: a.WorkerID, Reason: *a.DeclineReason, FinishedAt: *a.FinishedAt}
		if a.NodeID != nil {
			d.NodeID = *a.NodeID
		}
		out = append(out, d)
	}
	return out
}

// admitLocked runs rules 0 to 6 for job j on worker w at now. Caller holds r.mu.
func (r *InMemoryRepository) admitLocked(j *domain.Job, w *domain.Worker, mem domain.MemoryHeadroom, cooldown time.Duration, now time.Time) bool {
	if j.Requirements.IsEmpty() {
		return true // rule 0
	}
	pw := domain.PlacementWorker{WorkerID: w.ID, ChecksResources: w.ChecksResources}
	if w.NodeID != nil {
		pw.Node = r.nodeSnapshotLocked(*w.NodeID, now)
	}
	ok, _ := domain.Admit(domain.AdmissionInput{
		Requirements: j.Requirements, Worker: pw, Declines: r.declinesLocked(j.ID), Memory: mem, Cooldown: cooldown, Now: now,
	})
	return ok
}

// holdableLocked is holdable(j) with its reason over the workers present for j's type at now
// (HEALTHY, heartbeat within workerTimeout, supports the type; busy or not) and their nodes'
// current hardware rows. A job without requirements is holdable. Caller holds r.mu.
func (r *InMemoryRepository) holdableLocked(j *domain.Job, workerTimeout time.Duration, mem domain.MemoryHeadroom, now time.Time) domain.HoldableResult {
	if j.Requirements.IsEmpty() {
		return domain.HoldableResult{Holdable: true}
	}
	ids := make([]string, 0, len(r.workers))
	for id := range r.workers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	var present []domain.PlacementWorker
	for _, id := range ids {
		w := r.workers[id]
		if w.Status != domain.WorkerStatusHealthy || !w.LastHeartbeatAt.After(now.Add(-workerTimeout)) || !w.SupportsTask(j.TaskType) {
			continue
		}
		pw := domain.PlacementWorker{WorkerID: id, ChecksResources: w.ChecksResources}
		if w.NodeID != nil {
			pw.Node = &domain.NodeSnapshot{NodeID: *w.NodeID}
			if n := r.nodes[*w.NodeID]; n != nil && len(n.hardware) > 0 {
				hw := cloneHardware(n.hardware[len(n.hardware)-1].hardware)
				pw.Node.Hardware = &hw
			}
		}
		present = append(present, pw)
	}
	return domain.Holdable(j.Requirements, j.TaskType, present, mem)
}

// claimNodeLocked is attempts.node_id of a claim of j by workerID: for the own arm the reservation's
// node (ADR-0023 Section 5.4, decision D1), otherwise the worker's current node; nil for a job
// without requirements. Caller holds r.mu.
func (r *InMemoryRepository) claimNodeLocked(j *domain.Job, workerID string, ownArm bool) *string {
	if j.Requirements.IsEmpty() {
		return nil
	}
	if ownArm && j.AssignedNodeID != nil {
		return cloneString(j.AssignedNodeID)
	}
	return r.placementNodeLocked(j, workerID)
}

// markClaimedLocked applies the placement writes of every claim (ADR-0023 Section 6.1.3): the four
// unplaceable columns cleared, and waiting_since moved to now for a job with requirements.
func markClaimedLocked(j *domain.Job, now time.Time) {
	j.UnplaceableSince, j.UnplaceableReason, j.UnplaceableDetail, j.UnplaceableEpisodeAt = nil, nil, nil, nil
	markWaitingLocked(j, now)
}

// markWaitingLocked sets waiting_since to now for a job with requirements (ADR-0023 Section 6.1.3:
// it becomes waiting, or is reserved or claimed).
func markWaitingLocked(j *domain.Job, now time.Time) {
	if !j.Requirements.IsEmpty() {
		at := now
		j.WaitingSince = &at
	}
}
