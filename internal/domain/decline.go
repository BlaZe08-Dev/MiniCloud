package domain

import "time"

// Pure decline decisions of ADR-0023 Sections 7.1 to 7.3 (slice V2-3d1): the outcome of a decline,
// the cool-down scope, and the three event payloads. Storage supplies the inputs.

// DeclineOutcome is what a decline does to its job.
type DeclineOutcome string

const (
	DeclineRequeue DeclineOutcome = "requeue" // RUNNING -> QUEUED
	DeclineCap     DeclineOutcome = "cap"     // RUNNING -> FAILED, JOB_FAILED {reason: declined_cap}
	DeclineCancel  DeclineOutcome = "cancel"  // CANCEL_REQUESTED -> CANCELLED, resolved_by worker_declined
)

// JobState is the job state the outcome moves to.
func (o DeclineOutcome) JobState() JobState {
	switch o {
	case DeclineCap:
		return StateFailed
	case DeclineCancel:
		return StateCancelled
	default:
		return StateQueued
	}
}

// ResolveDecline decides a decline. declines is the job's DECLINED count including this decline.
// CANCEL_REQUESTED wins over the cap (ADR-0017 INV-8); otherwise a count that reaches maxDeclines
// fails the job and one fewer requeues it (ADR-0023 Section 7.2).
func ResolveDecline(job JobState, declines, maxDeclines int) DeclineOutcome {
	switch {
	case job == StateCancelRequested:
		return DeclineCancel
	case declines >= maxDeclines:
		return DeclineCap
	default:
		return DeclineRequeue
	}
}

// DeclineCooldownScope is the cool-down scope of a decline reason: the whole node after memory, only
// the declining worker after probe_unknown (OV-8) and container_unavailable (ADR-0024 AM-1).
func DeclineCooldownScope(r DeclineReason) string {
	if r == DeclineMemory {
		return "node"
	}
	return "worker"
}

// DeclinedDetails is the JOB_DECLINED payload (ADR-0023 Section 7.3). nodeID is "" when the attempt
// has none (a probe_unknown decline without a node), reported as null. cooldownUntil is the decline
// time plus the cool-down.
func DeclinedDetails(a *Attempt, reason DeclineReason, declines int, now time.Time, cooldown time.Duration, from, to JobState) map[string]any {
	var node any
	if a.NodeID != nil {
		node = *a.NodeID
	}
	return map[string]any{
		"attempt_id":     a.ID,
		"attempt_no":     a.AttemptNo,
		"worker_id":      a.WorkerID,
		"node_id":        node,
		"reason":         string(reason),
		"cooldown_scope": DeclineCooldownScope(reason),
		"declines":       declines,
		"cooldown_until": now.Add(cooldown).UTC().Format(time.RFC3339Nano),
		"from_state":     string(from),
		"to_state":       string(to),
	}
}

// DeclineCapFailedDetails is the JOB_FAILED payload of the refusal cap.
func DeclineCapFailedDetails(declines int, last DeclineReason) map[string]any {
	return map[string]any{"reason": string(FailureDeclinedCap), "declines": declines, "last_reason": string(last)}
}

// DeclineCancelledDetails is the JOB_CANCELLED payload of a decline on a CANCEL_REQUESTED job.
func DeclineCancelledDetails() map[string]any {
	return map[string]any{"resolved_by": "worker_declined"}
}

// ContainerTaskType is the task_type of container jobs (ADR-0024 Section 4.1).
const ContainerTaskType = "container"

// ValidateDecline checks a decline against its job and attempt before anything is written
// (ADR-0023 Section 7.1): a known reason, a job with memory demand, a node for a memory decline, and
// container_unavailable only for a container job (ADR-0025 Section 7.4, ADR-0024 AM-4).
func ValidateDecline(reason DeclineReason, taskType string, req *Requirements, nodeID *string) error {
	if !reason.Valid() {
		return ErrInvalidRequest
	}
	if req == nil || req.MemoryMB == nil || (reason == DeclineMemory && nodeID == nil) ||
		(reason == DeclineContainerUnavailable && taskType != ContainerTaskType) {
		return ErrDeclineNotAllowed
	}
	return nil
}
