package domain

import (
	"errors"
	"fmt"
	"time"
)

var (
	ErrJobNotFound           = errors.New("job not found")
	ErrAttemptNotFound       = errors.New("attempt not found")
	ErrWorkerNotFound        = errors.New("worker not found")
	ErrWorkerMismatch        = errors.New("worker mismatch: reporting worker is not assigned to attempt")
	ErrStaleAttempt          = errors.New("stale attempt: attempt ID or lease token does not match active attempt")
	ErrUnknownTaskType       = errors.New("unknown or unsupported task type")
	ErrPayloadTooLarge       = errors.New("payload exceeds maximum allowed size")
	ErrOutputTooLarge        = errors.New("output exceeds maximum allowed size")
	ErrTaskTimeout           = errors.New("task execution timed out")
	ErrNoWorkersAvailable    = errors.New("no healthy workers with available capacity")
	ErrWorkerUnhealthy       = errors.New("worker is unhealthy; heartbeat required to resume work")
	ErrNoQueuedJobs          = errors.New("no queued jobs available")
	ErrInvalidRequest        = errors.New("invalid request payload or parameters")
	ErrJobAlreadyTerminal    = errors.New("job is already in a terminal state")
	ErrJobNotQueued          = errors.New("job is not in QUEUED state")
	ErrWorkerTaskUnsupported = errors.New("worker does not support task type")
	ErrWorkerNoCapacity      = errors.New("worker has no available capacity")

	// ErrLeaseExpired is returned when a renewal or commit names an attempt that the lease
	// sweeper already marked LOST (ADR-0014).
	ErrLeaseExpired = errors.New("attempt lease expired and was marked lost")

	// ErrDeclineNotAllowed is returned for a decline of a job without memory_mb, or a memory decline by
	// an attempt with no node_id (ADR-0023 Section 7.1); the API maps it to 409 DECLINE_NOT_ALLOWED.
	ErrDeclineNotAllowed = errors.New("decline not allowed: the job has no memory demand or the attempt has no node")

	// ErrNodeNotFound is returned when a node ID names no registered node: for telemetry, and for
	// a worker registration whose node_id is unknown (ADR-0022 Sections 3.3 and 4.3).
	ErrNodeNotFound = errors.New("node not found")
	// ErrTelemetryOutOfOrder is returned for a telemetry report in the same session whose seq is not
	// greater than the stored one (ADR-0022 Section 3.3). It is never returned for a missing node.
	ErrTelemetryOutOfOrder = errors.New("telemetry report out of order")
	// ErrNodeRateLimited matches (errors.Is) the NodeRateLimitedError returned when a changed
	// hardware report arrives inside the minimum interval (ADR-0022 Section 4.1).
	ErrNodeRateLimited = errors.New("node hardware update rate limited")
	// ErrUnsupportedContractVersion is returned for a node report whose contract_version is not in
	// the supported set (ADR-0022 Section 4.1); the API maps it to 400 UNSUPPORTED_CONTRACT_VERSION.
	ErrUnsupportedContractVersion = errors.New("unsupported contract version")
	// ErrNodeLimitReached is returned when a new node ID would exceed MINICLOUD_NODE_MAX_COUNT; the
	// API maps it to 429 NODE_LIMIT_REACHED without Retry-After (V2-1c, audit A-04).
	ErrNodeLimitReached = errors.New("node limit reached")
)

// NodeRateLimitedError is the rate-limit rejection of a node registration. RetryAfter is a whole
// number of seconds (rounded up, at least one second), computed from the repository clock. It
// matches errors.Is(err, ErrNodeRateLimited).
type NodeRateLimitedError struct {
	RetryAfter time.Duration
}

func (e *NodeRateLimitedError) Error() string {
	return fmt.Sprintf("%s: retry after %d s", ErrNodeRateLimited.Error(), e.RetryAfterSeconds())
}

// RetryAfterSeconds returns RetryAfter in whole seconds.
func (e *NodeRateLimitedError) RetryAfterSeconds() int {
	return int(e.RetryAfter / time.Second)
}

func (e *NodeRateLimitedError) Unwrap() error { return ErrNodeRateLimited }

// InvalidStateTransitionError is returned when a requested state transition violates the state machine.
type InvalidStateTransitionError struct {
	From JobState
	To   JobState
}

func (e *InvalidStateTransitionError) Error() string {
	return fmt.Sprintf("invalid job state transition from %s to %s", e.From, e.To)
}

// NewInvalidTransitionError creates a typed InvalidStateTransitionError.
func NewInvalidTransitionError(from, to JobState) error {
	return &InvalidStateTransitionError{From: from, To: to}
}

// WorkerMismatchError indicates that a reporting worker attempted to commit an attempt assigned to a different worker.
// Its Error method returns ErrWorkerMismatch.Error() to prevent leaking the assigned worker ID to external clients.
type WorkerMismatchError struct {
	AssignedWorker  string
	ReportingWorker string
}

func (e *WorkerMismatchError) Error() string {
	return ErrWorkerMismatch.Error()
}

func (e *WorkerMismatchError) Unwrap() error {
	return ErrWorkerMismatch
}
