package storage

import (
	"context"
	"crypto/subtle"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// DeclineAttempt is the in-memory counterpart of postgres.Repository.DeclineAttempt (ADR-0023
// Sections 7.1 to 7.3): the same checks in CommitAttempt's order, the same writes, under the
// repository mutex with the injected clock. The DECLINED attempt is read by the same cool-down and
// NodeSnapshot code as a database row (declinesLocked, nodeSnapshotLocked).
func (r *InMemoryRepository) DeclineAttempt(ctx context.Context, jobID, attemptID, leaseToken, workerID string, reason domain.DeclineReason, p DeclineParams) (*domain.Job, error) {
	if p.MaxDeclines < 1 {
		return nil, domain.ErrInvalidRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	// ADR-0025 Section 6.6: attempt, token and worker are checked before the job's state.
	if err := r.checkAttemptCredentialsLocked(jobID, attemptID, leaseToken, workerID); err != nil {
		return nil, err
	}

	job, exists := r.jobs[jobID]
	if !exists {
		return nil, domain.ErrJobNotFound
	}
	if job.State.IsTerminal() {
		// Only a still-RUNNING current attempt is closed and recorded; a replayed decline writes nothing.
		if a, ok := r.attempts[attemptID]; ok && a.JobID == job.ID && a.State == domain.AttemptRunning && job.CurrentAttemptID == attemptID {
			r.rejectTerminalCommitLocked(job, attemptID, workerID)
		}
		return nil, domain.ErrJobAlreadyTerminal
	}
	if lost, ok := r.attempts[attemptID]; ok && lost.JobID == job.ID && lost.State == domain.AttemptLost {
		return nil, domain.ErrLeaseExpired
	}
	if job.CurrentAttemptID != attemptID {
		return nil, domain.ErrStaleAttempt
	}
	att, exists := r.attempts[attemptID]
	if !exists {
		return nil, domain.ErrAttemptNotFound
	}
	if att.State != domain.AttemptRunning {
		return nil, domain.ErrStaleAttempt
	}
	if subtle.ConstantTimeCompare([]byte(att.LeaseTokenHash), []byte(domain.HashLeaseToken(leaseToken))) != 1 {
		return nil, domain.ErrStaleAttempt
	}
	if att.WorkerID != workerID {
		return nil, &domain.WorkerMismatchError{AssignedWorker: att.WorkerID, ReportingWorker: workerID}
	}
	if err := domain.ValidateDecline(reason, job.TaskType, job.Requirements, att.NodeID); err != nil {
		return nil, err
	}

	declines := r.declinedCountLocked(job.ID) + 1
	outcome := domain.ResolveDecline(job.State, declines, p.MaxDeclines)
	target := outcome.JobState()
	from := job.State
	if err := job.TransitionTo(target); err != nil {
		return nil, err
	}

	now := r.clock.Now()
	rs := reason
	att.State, att.DeclineReason, att.FinishedAt = domain.AttemptDeclined, &rs, &now
	att.Error, att.ErrorClass, att.ExitCode, att.Output = "declined: "+string(reason), "", 0, ""
	job.UpdatedAt, job.NotBefore = now, nil
	if outcome == domain.DeclineRequeue {
		markWaitingLocked(job, now)
	}

	event := func(typ domain.JobEventType, details map[string]any) {
		f, to := from, target
		r.recordEventLocked(&domain.JobEvent{JobID: jobID, AttemptID: &attemptID, EventType: typ, FromState: &f, ToState: &to, CreatedAt: now, Details: details})
	}
	event(domain.JobEventDeclined, domain.DeclinedDetails(att, reason, declines, now, p.Cooldown, from, target))
	switch outcome {
	case domain.DeclineCap:
		event(domain.JobEventFailed, domain.DeclineCapFailedDetails(declines, reason))
	case domain.DeclineCancel:
		event(domain.JobEventCancelled, domain.DeclineCancelledDetails())
	}
	copied := *job
	return &copied, nil
}

// declinedCountLocked counts the DECLINED attempts of a job. Caller holds r.mu.
func (r *InMemoryRepository) declinedCountLocked(jobID string) int {
	n := 0
	for _, a := range r.attempts {
		if a.JobID == jobID && a.State == domain.AttemptDeclined {
			n++
		}
	}
	return n
}
