package storage

import (
	"context"
	"sort"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// The two sweeper steps of ADR-0023 slice V2-3c in memory: the same rules as PostgreSQL
// (postgres/unplaceable.go) under the repository mutex, at the injected clock.

var _ UnplaceableRepository = (*InMemoryRepository)(nil)

// waitingRequirementJobsLocked returns the QUEUED or RETRYING jobs with requirements that pick
// accepts, oldest first, at most limit. Caller holds r.mu.
func (r *InMemoryRepository) waitingRequirementJobsLocked(limit int, pick func(*domain.Job) bool) []*domain.Job {
	var out []*domain.Job
	for _, j := range r.jobs {
		if (j.State == domain.StateQueued || j.State == domain.StateRetrying) && !j.Requirements.IsEmpty() && pick(j) {
			out = append(out, j)
		}
	}
	sort.Slice(out, func(a, b int) bool {
		if !out[a].CreatedAt.Equal(out[b].CreatedAt) {
			return out[a].CreatedAt.Before(out[b].CreatedAt)
		}
		return out[a].ID < out[b].ID
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

func strIs(a *string, b string) bool { return a != nil && *a == b }

// MarkUnplaceable is sweeper step 1 (ADR-0023 Section 6.1.3).
func (r *InMemoryRepository) MarkUnplaceable(ctx context.Context, p UnplaceableParams) (UnplaceableResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	jobs := r.waitingRequirementJobsLocked(p.Limit, func(*domain.Job) bool { return true })
	res := UnplaceableResult{Candidates: len(jobs)}
	for _, j := range jobs {
		h := r.holdableLocked(j, p.WorkerTimeout, p.Memory, now)
		if h.Holdable {
			if j.UnplaceableSince != nil {
				j.UnplaceableSince, j.UnplaceableReason, j.UnplaceableDetail, j.UnplaceableEpisodeAt = nil, nil, nil, nil
				markWaitingLocked(j, now) // the never-admitted period starts when the job becomes holdable
				res.Cleared++
			}
			continue
		}
		reason, detail := h.Reason, h.Detail
		switch {
		case j.UnplaceableSince == nil:
			at := now
			j.UnplaceableSince = &at
			res.Marked++
		case j.UnplaceableReason == nil || *j.UnplaceableReason != reason || !strIs(j.UnplaceableDetail, detail):
			res.Refreshed++
		}
		j.UnplaceableReason, j.UnplaceableDetail = &reason, &detail
		if j.UnplaceableEpisodeAt == nil && !j.UnplaceableSince.After(now.Add(-p.WorkerTimeout)) {
			at := now
			j.UnplaceableEpisodeAt = &at
			r.recordEventLocked(&domain.JobEvent{
				JobID: j.ID, EventType: domain.JobEventUnplaceable, CreatedAt: now,
				Details: UnplaceableEventDetails(reason, detail, *j.UnplaceableSince, p.Timeout),
			})
			res.Episodes++
		}
	}
	return res, nil
}

// FailUnplaceable is sweeper step 2 (ADR-0023 Sections 6.1.3 and 6.1.5). p.Timeout 0 fails nothing.
func (r *InMemoryRepository) FailUnplaceable(ctx context.Context, p UnplaceableParams) (UnplaceableResult, error) {
	if p.Timeout <= 0 {
		return UnplaceableResult{}, nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := r.clock.Now()
	deadline := now.Add(-p.Timeout)
	jobs := r.waitingRequirementJobsLocked(p.Limit, func(j *domain.Job) bool {
		return (j.UnplaceableEpisodeAt != nil && j.UnplaceableSince != nil && !j.UnplaceableSince.After(deadline)) ||
			(j.WaitingSince != nil && !j.WaitingSince.After(deadline))
	})
	res := UnplaceableResult{Candidates: len(jobs)}
	for _, j := range jobs {
		h := r.holdableLocked(j, p.WorkerTimeout, p.Memory, now)
		var reason domain.PlacementFailureReason
		var ureason domain.UnplaceableReason
		var detail string
		switch {
		case !h.Holdable && j.UnplaceableEpisodeAt != nil && j.UnplaceableSince != nil && !j.UnplaceableSince.After(deadline):
			reason, ureason, detail = domain.FailureUnplaceable, h.Reason, h.Detail
		case h.Holdable && j.UnplaceableSince == nil && j.WaitingSince != nil && !j.WaitingSince.After(deadline):
			reason, ureason, detail = domain.FailureNotAdmitted, domain.UnplaceableNotAdmitted, NotAdmittedDetail(p.Timeout)
			since := *j.WaitingSince
			j.UnplaceableSince, j.UnplaceableEpisodeAt = &since, nil
		default:
			continue
		}
		from := j.State
		if err := j.TransitionTo(domain.StateFailed); err != nil {
			return res, err
		}
		j.UpdatedAt, j.NotBefore = now, nil
		j.ClearAssignment()
		j.UnplaceableReason, j.UnplaceableDetail = &ureason, &detail
		to := domain.StateFailed
		r.recordEventLocked(&domain.JobEvent{
			JobID: j.ID, EventType: domain.JobEventFailed, FromState: &from, ToState: &to, CreatedAt: now,
			Details: PlacementFailedDetails(reason, ureason, detail, *j.UnplaceableSince, p.Timeout),
		})
		res.Failed++
	}
	return res, nil
}
