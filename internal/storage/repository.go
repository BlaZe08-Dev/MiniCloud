package storage

import (
	"context"
	"errors"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// Open-job limit defaults and errors (ADR-0025 Section 8.1, V3-2e).
const (
	DefaultClientMaxOpenJobs = 1000
	DefaultGlobalMaxOpenJobs = 10000
)

var (
	// ErrQueueLimit is returned when an authenticated client reaches its non-terminal job limit
	// (429 QUEUE_LIMIT with Retry-After: 1).
	ErrQueueLimit = errors.New("client open-job limit reached")
	// ErrQueueFull is returned when the cluster reaches the global non-terminal job limit
	// (503 QUEUE_FULL with Retry-After: 1).
	ErrQueueFull = errors.New("global open-job limit reached")
)

// OpenJobLimitConfigurable is implemented by repositories that enforce per-client and global
// open-job caps inside SubmitJob's insert transaction (ADR-0025 Section 8.1).
type OpenJobLimitConfigurable interface {
	SetOpenJobLimits(clientMax, globalMax int)
}

// JobStateCounter is implemented by repositories that count jobs per state for the
// minicloud_jobs gauge (ADR-0028 Section 5.2). States with no job may be absent from the map.
type JobStateCounter interface {
	CountJobsByState(ctx context.Context) (map[domain.JobState]int, error)
}

// Repository defines the interface for persisting jobs, attempts, and workers.
// In Milestone 1-2, this is implemented in-memory. PostgreSQL implementation arrives in Phase 3.
type Repository interface {
	// Job operations
	CreateJob(ctx context.Context, job *domain.Job) error
	GetJob(ctx context.Context, id string) (*domain.Job, error)
	ListQueuedJobs(ctx context.Context) ([]*domain.Job, error)
	// ListJobs returns one page of job summaries, newest first (created_at DESC, id DESC); never nil.
	ListJobs(ctx context.Context, q JobListQuery) ([]*JobSummary, error)
	// CountOpenJobs returns the count of non-terminal jobs (not SUCCEEDED, FAILED, CANCELLED),
	// scoped to ownerClientID when non-nil or across all jobs when nil (ADR-0025 Section 8).
	CountOpenJobs(ctx context.Context, ownerClientID *string) (int, error)

	// Attempt operations
	GetAttempt(ctx context.Context, id string) (*domain.Attempt, error)
	ListAttemptsByJob(ctx context.Context, jobID string) ([]*domain.Attempt, error)

	// Worker operations
	UpsertWorker(ctx context.Context, worker *domain.Worker) error
	// RecordHeartbeat refreshes last_heartbeat_at and sets HEALTHY, except that a DRAINING worker stays
	// DRAINING (ADR-0026 Section 7.2); draining reports that it is. Unknown: ErrWorkerNotFound.
	RecordHeartbeat(ctx context.Context, workerID string, availableSlots int) (draining bool, err error)
	GetWorker(ctx context.Context, id string) (*domain.Worker, error)
	ListWorkers(ctx context.Context) ([]*domain.Worker, error)
	ReapStaleWorkers(ctx context.Context, olderThan time.Duration) ([]string, error)

	// Atomic multi-entity lifecycle operations (Slice 3a / 3c / 3d)
	SubmitJob(ctx context.Context, job *domain.Job) error
	DispatchJob(ctx context.Context, jobID string, workerID string) (*domain.Attempt, error)
	DispatchNextJob(ctx context.Context, workerID string) (*domain.Job, *domain.Attempt, error)
	// CommitAttempt records a worker's outcome for its RUNNING attempt. A success completes the
	// job. A failure is resolved by domain.ResolveFailure under the job lock: cancel wins on a
	// CANCEL_REQUESTED job, a PERMANENT class or an exhausted max_attempts budget fails the job, and
	// otherwise the job goes to RETRYING with not_before = now + backoff(attempt_no). backoff is
	// required for a failure that may retry (nil is rejected with ErrInvalidRequest, so no hidden
	// randomness is used) and is ignored otherwise. The error class is validated with
	// domain.NormalizeWorkerErrorClass; LEASE_EXPIRED is never accepted here.
	CommitAttempt(ctx context.Context, jobID, attemptID, leaseToken, workerID string, outcome domain.AttemptOutcome, backoff domain.BackoffFunc) (*domain.Job, error)
	// DeclineAttempt hands a claimed, RUNNING attempt back before it executes (ADR-0023 Section 7.1):
	// the attempt becomes DECLINED and the job is requeued, failed by the refusal cap
	// (reason declined_cap) or, if cancel was requested, cancelled. Checks and errors are those of
	// CommitAttempt (ErrJobAlreadyTerminal, ErrLeaseExpired, ErrStaleAttempt, ErrWorkerMismatch),
	// including accept-until-swept. A job without memory_mb, or a memory decline by an attempt without
	// a node, returns domain.ErrDeclineNotAllowed and writes nothing. The settings arrive per call.
	DeclineAttempt(ctx context.Context, jobID, attemptID, leaseToken, workerID string, reason domain.DeclineReason, p DeclineParams) (*domain.Job, error)
	CancelJob(ctx context.Context, jobID string) (*domain.Job, error)

	// Lease operations (Phase 4, ADR-0014). Time is read from the repository clock: database
	// time in PostgreSQL, the injected Clock in memory.
	//
	// RenewLease extends the lease of a RUNNING attempt to now + the configured lease duration,
	// under the symmetric accept-until-swept rule: a lease that has passed but not yet been swept
	// is still renewed. On a CANCEL_REQUESTED job it returns CancelRequested without extending the
	// lease. Errors follow the 409 evaluation order: ErrJobAlreadyTerminal, ErrLeaseExpired (the
	// attempt was swept to LOST), then ErrStaleAttempt (superseded, not RUNNING, wrong token),
	// then ErrWorkerMismatch. A renewal records no event.
	RenewLease(ctx context.Context, jobID, attemptID, leaseToken, workerID string) (*domain.LeaseRenewal, error)
	// SweepExpiredLeases closes RUNNING attempts whose lease has passed and resolves their jobs
	// (retry with backoff, fail, or cancel). It receives the caller-owned grace state and performs
	// the only authoritative grace check inside the row locks. A lock timeout or SKIP LOCKED skip
	// on one candidate is reported in the result, not as an error; only a returned error is a
	// failed tick.
	SweepExpiredLeases(ctx context.Context, params domain.SweepParams) (*domain.SweepResult, error)

	// Now returns the repository clock: database time in PostgreSQL, the injected Clock in
	// memory. The lease sweeper derives every grace instant from it so that grace state and the
	// in-lock grace check share one clock domain (owner decision Q-1).
	Now(ctx context.Context) (time.Time, error)

	// Node operations (ADR-0022, slice V2-1b). Time is the repository clock: database time in
	// PostgreSQL, the injected Clock in memory.
	//
	// RegisterNode registers or re-registers a node (ADR-0022 Section 8.1). It is idempotent per
	// node ID. The hardware content hash decides: no hardware row yet inserts version 1; the same
	// hash inserts nothing and refreshes display_name and last_seen_at only when the name or the
	// assigned interval changed or last_seen_at is at least domain.NodeLastSeenRefresh old; a different
	// hash is limited by domain.HardwareChangeLimit over the kept history, under the per-node lock (a
	// rejection returns *domain.NodeRateLimitedError, matches domain.ErrNodeRateLimited, and writes
	// nothing) and otherwise inserts version + 1 and prunes
	// to the newest domain.MaxHardwareHistory rows in the same transaction. An invalid
	// registration returns domain.ErrInvalidRequest and writes nothing. Every accepted registration
	// stores telemetryInterval (the coordinator's current setting) as the node's assigned interval;
	// a rejected one stores nothing.
	RegisterNode(ctx context.Context, reg domain.NodeRegistration, limit domain.HardwareChangePolicy, telemetryInterval time.Duration) (*domain.NodeRegistrationResult, error)
	// RecordNodeTelemetry stores the latest telemetry sample of a registered node. An unknown node
	// returns domain.ErrNodeNotFound (never ErrTelemetryOutOfOrder). A report of the same session
	// whose seq is not greater than the stored one returns domain.ErrTelemetryOutOfOrder and
	// changes nothing, received_at included (ADR-0022 Section 3.3). An accepted report gets
	// expires_at = received_at + 3 x the interval stored for the node before this report
	// (domain.TelemetryExpiresAt), and then telemetryInterval becomes the stored interval.
	RecordNodeTelemetry(ctx context.Context, nodeID string, report domain.NodeTelemetryReport, telemetryInterval time.Duration) error
	// GetNode returns the read model of one node, or domain.ErrNodeNotFound.
	GetNode(ctx context.Context, nodeID string) (*domain.NodeView, error)
	// ListNodes returns one page of nodes ordered by ID ascending: only IDs greater than afterID
	// ("" means from the start), at most limit rows. limit must be 1..domain.MaxNodePageSize, else
	// domain.ErrInvalidRequest. The result is never nil.
	ListNodes(ctx context.Context, afterID string, limit int) ([]*domain.NodeView, error)
	// CountNodes returns the number of registered nodes.
	CountNodes(ctx context.Context) (int, error)
	// NodeSnapshot returns the admission inputs of one node (ADR-0023 Sections 5.2 and 5.3), read as
	// one snapshot: the current hardware row, the latest telemetry, the assigned telemetry interval,
	// the demand snapshot of every PENDING or RUNNING attempt with attempts.node_id = nodeID (ordered
	// by started_at), and the summed demand of the live reservations with jobs.assigned_node_id =
	// nodeID (assigned_worker_id set and assignment_expires_at > now). It never reads
	// workers.node_id, so a re-registration cannot move demand (ADR-0022 Section 7.2). An unknown
	// node returns domain.ErrNodeNotFound. Nothing in placement calls it before V2-3c.
	NodeSnapshot(ctx context.Context, nodeID string) (*domain.NodeSnapshot, error)

	// Event operations
	ListEventsByJob(ctx context.Context, jobID string) ([]*domain.JobEvent, error)

	// DeleteExpiredAuditEvents deletes at most limit audit events older than retention before the
	// repository clock, oldest first, and returns how many it deleted (ADR-0025 Section 9.2). It
	// touches only audit_events, in its own statement. A non-positive retention deletes nothing.
	DeleteExpiredAuditEvents(ctx context.Context, retention time.Duration, limit int) (int, error)

	// Liveness and health checks
	Ping(ctx context.Context) error
}
