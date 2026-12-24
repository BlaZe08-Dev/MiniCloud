package postgres

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Ensure Repository satisfies storage.Repository at compile time.
var _ storage.Repository = (*Repository)(nil)
var _ storage.JobStateCounter = (*Repository)(nil)

// Repository implements storage.Repository backed by PostgreSQL.
//
// DISTRIBUTED LOCKING ORDER INVARIANT:
// To guarantee mathematical deadlock prevention across all concurrent multi-table transactions,
// row-level locks (SELECT ... FOR UPDATE) MUST ALWAYS be acquired in this strict order:
//  1. jobs
//  2. workers
//  3. attempts
//  4. results (insert-only)
//  5. job_events (insert-only)
//
// Never acquire locks in reverse or mixed order (e.g., workers before jobs).
type Repository struct {
	pool *pgxpool.Pool

	leaseDuration    time.Duration
	sweepLockTimeout time.Duration
	// placement holds the inputs of SubmitJob and DispatchNextJob (SetPlacementSettings, ADR-0023 V2-3c D5).
	placement storage.PlacementSettings
	// placementMu guards placement: SetPlacementSettings may run while requests read it (F-V2-3c-audit-2).
	// leaseDuration, sweepLockTimeout and nodeMaxCount have no setter (constructor options only), so they cannot race.
	placementMu  sync.RWMutex
	nodeMaxCount int

	limitsMu          sync.RWMutex
	clientMaxOpenJobs int
	globalMaxOpenJobs int

	// queryObserver receives the duration of every exported method (WithQueryObserver); nil: none.
	queryObserver QueryObserver
}

// QueryObserver receives the name of a repository method and how long the call took
// (minicloud_db_query_duration_seconds, ADR-0028 Section 5.2). op is always a method name written
// in this package, a fixed list, never request data. It must be safe for concurrent use.
type QueryObserver func(op string, d time.Duration)

// WithQueryObserver reports the duration of every exported method to obs. Storage never imports
// internal/metrics (AM-5): the caller wires the callback.
func WithQueryObserver(obs QueryObserver) Option {
	return func(r *Repository) { r.queryObserver = obs }
}

// observe is deferred first in every exported method that reads or writes the database.
func (r *Repository) observe(op string, start time.Time) {
	if r.queryObserver != nil {
		r.queryObserver(op, time.Since(start))
	}
}

// DefaultSweepLockTimeout bounds how long the sweeper waits for a workers or attempts row lock
// (ADR-0014: PostgreSQL lock_timeout, default 5 s).
const DefaultSweepLockTimeout = 5 * time.Second

// Option configures a Repository.
type Option func(*Repository)

// WithLeaseDuration sets the attempt lease length stamped at dispatch and applied on renewal
// (default domain.DefaultLeaseDuration, 30 s). Non-positive values are ignored.
func WithLeaseDuration(d time.Duration) Option {
	return func(r *Repository) {
		if d > 0 {
			r.leaseDuration = d
		}
	}
}

// WithNodeMaxCount sets the node ceiling enforced for new nodes created by Enroll (0 = no cap).
func WithNodeMaxCount(n int) Option {
	return func(r *Repository) {
		if n > 0 {
			r.nodeMaxCount = n
		}
	}
}

// WithOpenJobLimits sets the per-client and global non-terminal job caps enforced inside SubmitJob
// (0 = unlimited).
func WithOpenJobLimits(clientMax, globalMax int) Option {
	return func(r *Repository) {
		r.clientMaxOpenJobs = clientMax
		r.globalMaxOpenJobs = globalMax
	}
}

// SetOpenJobLimits configures the per-client and global non-terminal job caps enforced inside
// SubmitJob's insert transaction (ADR-0025 Section 8.1).
func (r *Repository) SetOpenJobLimits(clientMax, globalMax int) {
	r.limitsMu.Lock()
	r.clientMaxOpenJobs = clientMax
	r.globalMaxOpenJobs = globalMax
	r.limitsMu.Unlock()
}

// ClientOpenJobLockID returns a stable 64-bit advisory lock key for ownerClientID in its own key
// space so SubmitJob serializes per-client open-job checks without blocking other clients.
func ClientOpenJobLockID(clientID string) int64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte("minicloud/submit-client:"))
	_, _ = h.Write([]byte(clientID))
	return int64(h.Sum64())
}

// countGlobalOpenJobsSQL counts all non-terminal jobs using idx_jobs_open (migration 000016).
// The `AND id <> ”` conjunct is always true (jobs.id is a non-empty primary key) and prevents
// PostgreSQL's planner from matching idx_jobs_open in a BitmapAnd on dispatch queries (V2-3h/V2-3i).
const countGlobalOpenJobsSQL = `SELECT count(*) FROM jobs WHERE state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED') AND id <> ''`

// CountOpenJobs returns the count of non-terminal jobs (not SUCCEEDED, FAILED, CANCELLED),
// scoped to ownerClientID when non-nil (served by idx_jobs_owner_open) or across all jobs when nil
// (served by idx_jobs_open, migration 000016).
func (r *Repository) CountOpenJobs(ctx context.Context, ownerClientID *string) (int, error) {
	defer r.observe("CountOpenJobs", time.Now())
	var n int
	var err error
	if ownerClientID != nil {
		err = r.pool.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE owner_client_id = $1 AND state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED')`, *ownerClientID).Scan(&n)
	} else {
		err = r.pool.QueryRow(ctx, countGlobalOpenJobsSQL).Scan(&n)
	}
	if err != nil {
		return 0, mapPgError(err)
	}
	return n, nil
}

// CountJobsByState implements storage.JobStateCounter with one grouped count.
func (r *Repository) CountJobsByState(ctx context.Context) (map[domain.JobState]int, error) {
	defer r.observe("CountJobsByState", time.Now())
	rows, err := r.pool.Query(ctx, `SELECT state, count(*) FROM jobs GROUP BY state`)
	if err != nil {
		return nil, mapPgError(err)
	}
	out := map[domain.JobState]int{}
	for rows.Next() {
		var st string
		var n int
		if err := rows.Scan(&st, &n); err != nil {
			rows.Close()
			return nil, mapPgError(err)
		}
		out[domain.JobState(st)] = n
	}
	if err := rows.Err(); err != nil {
		return nil, mapPgError(err)
	}
	return out, nil
}

// WithSweepLockTimeout sets the lock_timeout the sweeper applies while waiting for the workers
// and attempts row locks of one candidate (default DefaultSweepLockTimeout). Values below one
// millisecond are ignored.
func WithSweepLockTimeout(d time.Duration) Option {
	return func(r *Repository) {
		if d >= time.Millisecond {
			r.sweepLockTimeout = d
		}
	}
}

// NewRepository constructs a PostgreSQL repository wrapping a connection pool.
func NewRepository(pool *pgxpool.Pool, opts ...Option) *Repository {
	r := &Repository{
		pool:             pool,
		leaseDuration:    domain.DefaultLeaseDuration,
		sweepLockTimeout: DefaultSweepLockTimeout,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// Ping verifies database pool reachability.
func (r *Repository) Ping(ctx context.Context) error {
	defer r.observe("Ping", time.Now())
	return r.pool.Ping(ctx)
}

// Now returns database time (clock_timestamp()). A failed read is a connectivity error mapped like
// every other repository call, so the sweeper counts it as a failed tick.
func (r *Repository) Now(ctx context.Context) (time.Time, error) {
	defer r.observe("Now", time.Now())
	var now time.Time
	if err := r.pool.QueryRow(ctx, `SELECT clock_timestamp();`).Scan(&now); err != nil {
		return time.Time{}, mapPgError(err)
	}
	return now.UTC(), nil
}

// Pool returns the underlying pgxpool connection pool.
func (r *Repository) Pool() *pgxpool.Pool {
	return r.pool
}

// CreateJob persists a new job directly without audit events.
func (r *Repository) CreateJob(ctx context.Context, job *domain.Job) error {
	defer r.observe("CreateJob", time.Now())
	if job == nil || job.ID == "" {
		return domain.ErrInvalidRequest
	}

	query := `
		INSERT INTO jobs (id, task_type, payload, state, max_attempts, timeout_seconds, created_at, updated_at,
		                  req_memory_mb, req_os, req_arch,
		                  unplaceable_since, unplaceable_reason, unplaceable_detail, unplaceable_episode_at, waiting_since)
		VALUES ($1, $2, $3, $4, $5, $6, 
			COALESCE(NULLIF($7, '0001-01-01 00:00:00+00'::timestamptz), CURRENT_TIMESTAMP),
			COALESCE(NULLIF($8, '0001-01-01 00:00:00+00'::timestamptz), CURRENT_TIMESTAMP),
			$9, $10, $11, $12, $13, $14, $15, $16
		);
	`
	if err := validateRequirements(job); err != nil {
		return err
	}
	_, err := r.pool.Exec(ctx, query, append([]any{
		job.ID,
		job.TaskType,
		job.Payload,
		string(job.State),
		job.MaxAttempts,
		job.TimeoutSeconds,
		job.CreatedAt,
		job.UpdatedAt,
	}, jobPlacementArgs(job)...)...)
	if err != nil {
		return mapPgError(err)
	}
	return nil
}

// The ListJobs statements: one fixed text per filter, so each can use its index (000018 for an owner,
// idx_jobs_created_at otherwise). $1 limit, $2 and $3 cursor, then the state and the owner.
const (
	listJobsOwnerSQL = `SELECT id, task_type, state, created_at, updated_at FROM jobs
		WHERE owner_client_id = $4 AND (created_at, id) < ($2, $3) ORDER BY created_at DESC, id DESC LIMIT $1`
	listJobsOwnerStateSQL = `SELECT id, task_type, state, created_at, updated_at FROM jobs
		WHERE state = $4 AND owner_client_id = $5 AND (created_at, id) < ($2, $3) ORDER BY created_at DESC, id DESC LIMIT $1`
	listJobsOwnerlessSQL = `SELECT id, task_type, state, created_at, updated_at FROM jobs
		WHERE owner_client_id IS NULL AND (created_at, id) < ($2, $3) ORDER BY created_at DESC, id DESC LIMIT $1`
	listJobsOwnerlessStateSQL = `SELECT id, task_type, state, created_at, updated_at FROM jobs
		WHERE state = $4 AND owner_client_id IS NULL AND (created_at, id) < ($2, $3) ORDER BY created_at DESC, id DESC LIMIT $1`
	listJobsAllSQL = `SELECT id, task_type, state, created_at, updated_at FROM jobs
		WHERE (created_at, id) < ($2, $3) ORDER BY created_at DESC, id DESC LIMIT $1`
	listJobsAllStateSQL = `SELECT id, task_type, state, created_at, updated_at FROM jobs
		WHERE state = $4 AND (created_at, id) < ($2, $3) ORDER BY created_at DESC, id DESC LIMIT $1`
)

type rowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

func queryJobList(ctx context.Context, db rowsQuerier, q storage.JobListQuery) (pgx.Rows, error) {
	at, id := time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), "" // the first page: after a job that is newer than all
	if q.After != nil {
		at, id = q.After.CreatedAt, q.After.ID
	}
	state := string(q.State)
	switch {
	case q.AllOwners && state == "":
		return db.Query(ctx, listJobsAllSQL, q.Limit, at, id)
	case q.AllOwners:
		return db.Query(ctx, listJobsAllStateSQL, q.Limit, at, id, state)
	case q.Owner == nil && state == "":
		return db.Query(ctx, listJobsOwnerlessSQL, q.Limit, at, id)
	case q.Owner == nil:
		return db.Query(ctx, listJobsOwnerlessStateSQL, q.Limit, at, id, state)
	case state == "":
		return db.Query(ctx, listJobsOwnerSQL, q.Limit, at, id, *q.Owner)
	}
	return db.Query(ctx, listJobsOwnerStateSQL, q.Limit, at, id, state, *q.Owner)
}

// ListJobs returns one page of job summaries, newest first.
func (r *Repository) ListJobs(ctx context.Context, q storage.JobListQuery) ([]*storage.JobSummary, error) {
	defer r.observe("ListJobs", time.Now())
	if q.Limit < 1 || q.Limit > storage.MaxJobPageSize {
		return nil, domain.ErrInvalidRequest
	}
	rows, err := queryJobList(ctx, r.pool, q)
	if err != nil {
		return nil, mapPgError(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*storage.JobSummary, error) {
		var j storage.JobSummary
		return &j, row.Scan(&j.ID, &j.TaskType, &j.State, &j.CreatedAt, &j.UpdatedAt)
	})
	if err != nil {
		return nil, mapPgError(err)
	}
	return out, nil
}

// GetJob retrieves a job by ID, including its associated terminal result if one exists.
func (r *Repository) GetJob(ctx context.Context, id string) (*domain.Job, error) {
	defer r.observe("GetJob", time.Now())
	query := `
		SELECT id, task_type, payload, state, max_attempts, timeout_seconds, current_attempt_id, created_at, updated_at,
		       not_before, cancel_requested_at,
		       assigned_worker_id, assigned_at, assignment_expires_at, assignment_lapses, assignment_fallback_reason,
		       assigned_node_id, req_memory_mb, req_os, req_arch,
		                  unplaceable_since, unplaceable_reason, unplaceable_detail, unplaceable_episode_at, waiting_since,
		       owner_client_id
		FROM jobs
		WHERE id = $1;
	`
	var (
		job              domain.Job
		stateStr         string
		currentAttemptID *string
		place            jobPlacementScan
	)
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&job.ID,
		&job.TaskType,
		&job.Payload,
		&stateStr,
		&job.MaxAttempts,
		&job.TimeoutSeconds,
		&currentAttemptID,
		&job.CreatedAt,
		&job.UpdatedAt,
		&job.NotBefore,
		&job.CancelRequestedAt,
		&job.AssignedWorkerID,
		&job.AssignedAt,
		&job.AssignmentExpiresAt,
		&job.AssignmentLapses,
		&job.AssignmentFallbackReason,
		&job.AssignedNodeID,
		&place.memoryMB, &place.os, &place.arch,
		&job.UnplaceableSince, &place.reason, &job.UnplaceableDetail, &job.UnplaceableEpisodeAt, &job.WaitingSince,
		&job.OwnerClientID,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrJobNotFound
		}
		return nil, mapPgError(err)
	}
	place.apply(&job)
	job.State = domain.JobState(stateStr)
	if currentAttemptID != nil {
		job.CurrentAttemptID = *currentAttemptID
	}

	// Fetch terminal result if present
	resQuery := `
		SELECT attempt_id, exit_code, output, error, committed_at
		FROM results
		WHERE job_id = $1;
	`
	var res domain.Result
	var resAttemptID string
	var committedAt time.Time
	err = r.pool.QueryRow(ctx, resQuery, id).Scan(
		&resAttemptID,
		&res.ExitCode,
		&res.Output,
		&res.Error,
		&committedAt,
	)
	if err == nil {
		job.Result = &res
	} else if !errors.Is(err, pgx.ErrNoRows) {
		return nil, mapPgError(err)
	}

	return &job, nil
}

// ListQueuedJobs returns all jobs currently in StateQueued in FIFO order by creation time.
func (r *Repository) ListQueuedJobs(ctx context.Context) ([]*domain.Job, error) {
	defer r.observe("ListQueuedJobs", time.Now())
	query := `
		SELECT id, task_type, payload, state, max_attempts, timeout_seconds, current_attempt_id, created_at, updated_at,
		       not_before, cancel_requested_at
		FROM jobs
		WHERE state = 'QUEUED'
		   OR (state = 'RETRYING' AND (not_before IS NULL OR not_before <= clock_timestamp()))
		ORDER BY created_at ASC;
	`
	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer rows.Close()

	var jobs []*domain.Job
	for rows.Next() {
		var (
			job              domain.Job
			stateStr         string
			currentAttemptID *string
		)
		err := rows.Scan(
			&job.ID,
			&job.TaskType,
			&job.Payload,
			&stateStr,
			&job.MaxAttempts,
			&job.TimeoutSeconds,
			&currentAttemptID,
			&job.CreatedAt,
			&job.UpdatedAt,
			&job.NotBefore,
			&job.CancelRequestedAt,
		)
		if err != nil {
			return nil, mapPgError(err)
		}
		job.State = domain.JobState(stateStr)
		if currentAttemptID != nil {
			job.CurrentAttemptID = *currentAttemptID
		}
		jobs = append(jobs, &job)
	}
	if err := rows.Err(); err != nil {
		return nil, mapPgError(err)
	}
	return jobs, nil
}

// GetAttempt retrieves an attempt by ID with the stored hash (raw token is empty).
func (r *Repository) GetAttempt(ctx context.Context, id string) (*domain.Attempt, error) {
	defer r.observe("GetAttempt", time.Now())
	query := `
		SELECT id, job_id, attempt_no, worker_id, lease_token_hash, state, started_at, finished_at, exit_code, output, error,
		       lease_expires_at, error_class, node_id, demand_memory_mb, decline_reason
		FROM attempts
		WHERE id = $1;
	`
	var (
		att        domain.Attempt
		stateStr   string
		finishedAt *time.Time
		exitCode   *int
		output     *string
		errSummary *string
		errorClass *string
		decline    *string
	)
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&att.ID,
		&att.JobID,
		&att.AttemptNo,
		&att.WorkerID,
		&att.LeaseTokenHash,
		&stateStr,
		&att.StartedAt,
		&finishedAt,
		&exitCode,
		&output,
		&errSummary,
		&att.LeaseExpiresAt,
		&errorClass,
		&att.NodeID,
		&att.DemandMemoryMB,
		&decline,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrAttemptNotFound
		}
		return nil, mapPgError(err)
	}

	att.State = domain.AttemptState(stateStr)
	att.FinishedAt = finishedAt
	if exitCode != nil {
		att.ExitCode = *exitCode
	}
	if output != nil {
		att.Output = *output
	}
	if errSummary != nil {
		att.Error = *errSummary
	}
	if errorClass != nil {
		att.ErrorClass = domain.ErrorClass(*errorClass)
	}
	att.DeclineReason = (*domain.DeclineReason)(decline)
	return &att, nil
}

// ListAttemptsByJob returns all attempts for a job ordered monotonically by attempt number.
func (r *Repository) ListAttemptsByJob(ctx context.Context, jobID string) ([]*domain.Attempt, error) {
	defer r.observe("ListAttemptsByJob", time.Now())
	query := `
		SELECT id, job_id, attempt_no, worker_id, lease_token_hash, state, started_at, finished_at, exit_code, output, error,
		       lease_expires_at, error_class, node_id, demand_memory_mb, decline_reason
		FROM attempts
		WHERE job_id = $1
		ORDER BY attempt_no ASC;
	`
	rows, err := r.pool.Query(ctx, query, jobID)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer rows.Close()

	var attempts []*domain.Attempt
	for rows.Next() {
		var (
			att        domain.Attempt
			stateStr   string
			finishedAt *time.Time
			exitCode   *int
			output     *string
			errSummary *string
			errorClass *string
			decline    *string
		)
		err := rows.Scan(
			&att.ID,
			&att.JobID,
			&att.AttemptNo,
			&att.WorkerID,
			&att.LeaseTokenHash,
			&stateStr,
			&att.StartedAt,
			&finishedAt,
			&exitCode,
			&output,
			&errSummary,
			&att.LeaseExpiresAt,
			&errorClass,
			&att.NodeID,
			&att.DemandMemoryMB,
			&decline,
		)
		if err != nil {
			return nil, mapPgError(err)
		}
		att.State = domain.AttemptState(stateStr)
		att.FinishedAt = finishedAt
		if exitCode != nil {
			att.ExitCode = *exitCode
		}
		if output != nil {
			att.Output = *output
		}
		if errSummary != nil {
			att.Error = *errSummary
		}
		if errorClass != nil {
			att.ErrorClass = domain.ErrorClass(*errorClass)
		}
		att.DeclineReason = (*domain.DeclineReason)(decline)
		attempts = append(attempts, &att)
	}
	if err := rows.Err(); err != nil {
		return nil, mapPgError(err)
	}
	return attempts, nil
}

// UpsertWorker registers or updates a worker. AvailableSlots is dynamically derived in worker_capacity.
func (r *Repository) UpsertWorker(ctx context.Context, worker *domain.Worker) error {
	defer r.observe("UpsertWorker", time.Now())
	if worker == nil || worker.ID == "" {
		return domain.ErrInvalidRequest
	}

	status := worker.Status
	if status == "" {
		status = domain.WorkerStatusHealthy
	}

	query := `
		INSERT INTO workers (id, version, total_slots, status, supported_tasks, registered_at, last_heartbeat_at, executes_concurrently, node_id, checks_resources)
		VALUES ($1, $2, $3, $4, $5, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP, $6, $7, $8)
		ON CONFLICT (id) DO UPDATE 
		SET version = EXCLUDED.version,
			total_slots = EXCLUDED.total_slots,
			executes_concurrently = EXCLUDED.executes_concurrently,
			node_id = EXCLUDED.node_id,
			checks_resources = EXCLUDED.checks_resources,
			status = CASE WHEN workers.status = 'DRAINING' THEN 'DRAINING' ELSE EXCLUDED.status END, -- OD-50 B
			supported_tasks = EXCLUDED.supported_tasks,
			last_heartbeat_at = CURRENT_TIMESTAMP;
	`
	_, err := r.pool.Exec(ctx, query,
		worker.ID,
		worker.Version,
		worker.TotalSlots,
		string(status),
		worker.SupportedTasks,
		worker.ExecutesConcurrently,
		worker.NodeID,
		worker.ChecksResources,
	)
	if err != nil {
		return mapPgError(err)
	}
	return nil
}

// RecordHeartbeat updates a worker's last_heartbeat_at to CURRENT_TIMESTAMP and restores HEALTHY status;
// a DRAINING worker stays DRAINING (ADR-0026 Section 7.2), which the result reports.
func (r *Repository) RecordHeartbeat(ctx context.Context, workerID string, _ int) (bool, error) {
	defer r.observe("RecordHeartbeat", time.Now())
	query := `
		UPDATE workers
		SET last_heartbeat_at = CURRENT_TIMESTAMP,
		    status = CASE WHEN status = 'DRAINING' THEN 'DRAINING' ELSE 'HEALTHY' END
		WHERE id = $1
		RETURNING status = 'DRAINING';
	`
	var draining bool
	if err := r.pool.QueryRow(ctx, query, workerID).Scan(&draining); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return false, domain.ErrWorkerNotFound
		}
		return false, mapPgError(err)
	}
	return draining, nil
}

// SetWorkerDraining (ADR-0026 Section 7.2) locks the one workers row, changes its status when it is not
// already the target, and writes the audit row in the same transaction. It takes no other lock.
func (r *Repository) SetWorkerDraining(ctx context.Context, workerID string, drain bool) error {
	defer r.observe("SetWorkerDraining", time.Now())
	return r.inTx(ctx, func(tx pgx.Tx) error {
		var (
			status string
			nodeID *string
		)
		if err := tx.QueryRow(ctx, `SELECT status, node_id FROM workers WHERE id = $1 FOR UPDATE;`, workerID).Scan(&status, &nodeID); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return domain.ErrWorkerNotFound
			}
			return mapPgError(err)
		}
		draining := status == string(domain.WorkerStatusDraining)
		if drain == draining {
			return nil // already in the target state: no change, no audit row
		}
		to := domain.WorkerStatusHealthy
		if drain {
			to = domain.WorkerStatusDraining
		}
		if _, err := tx.Exec(ctx, `UPDATE workers SET status = $2 WHERE id = $1;`, workerID, string(to)); err != nil {
			return mapPgError(err)
		}
		return insertAudit(ctx, tx, storage.WorkerDrainAudit(ctx, workerID, nodeID, drain))
	})
}

// GetWorker retrieves a worker by ID with AvailableSlots computed from active attempts.
func (r *Repository) GetWorker(ctx context.Context, id string) (*domain.Worker, error) {
	defer r.observe("GetWorker", time.Now())
	query := `
		SELECT id, version, total_slots, status, supported_tasks, registered_at, last_heartbeat_at, available_slots,
		       (SELECT x.executes_concurrently FROM workers x WHERE x.id = worker_capacity.id),
		       (SELECT x.node_id FROM workers x WHERE x.id = worker_capacity.id),
		       (SELECT x.checks_resources FROM workers x WHERE x.id = worker_capacity.id)
		FROM worker_capacity
		WHERE id = $1;
	`
	var (
		w         domain.Worker
		statusStr string
	)
	err := r.pool.QueryRow(ctx, query, id).Scan(
		&w.ID,
		&w.Version,
		&w.TotalSlots,
		&statusStr,
		&w.SupportedTasks,
		&w.RegisteredAt,
		&w.LastHeartbeatAt,
		&w.AvailableSlots,
		&w.ExecutesConcurrently,
		&w.NodeID,
		&w.ChecksResources,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrWorkerNotFound
		}
		return nil, mapPgError(err)
	}
	w.Status = domain.WorkerStatus(statusStr)
	return &w, nil
}

// ListWorkers returns all workers with AvailableSlots derived from active attempts.
func (r *Repository) ListWorkers(ctx context.Context) ([]*domain.Worker, error) {
	defer r.observe("ListWorkers", time.Now())
	query := `
		SELECT id, version, total_slots, status, supported_tasks, registered_at, last_heartbeat_at, available_slots,
		       (SELECT x.executes_concurrently FROM workers x WHERE x.id = worker_capacity.id),
		       (SELECT x.node_id FROM workers x WHERE x.id = worker_capacity.id),
		       (SELECT x.checks_resources FROM workers x WHERE x.id = worker_capacity.id)
		FROM worker_capacity
		ORDER BY id ASC;
	`
	rows, err := r.pool.Query(ctx, query)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer rows.Close()

	var workers []*domain.Worker
	for rows.Next() {
		var (
			w         domain.Worker
			statusStr string
		)
		err := rows.Scan(
			&w.ID,
			&w.Version,
			&w.TotalSlots,
			&statusStr,
			&w.SupportedTasks,
			&w.RegisteredAt,
			&w.LastHeartbeatAt,
			&w.AvailableSlots,
			&w.ExecutesConcurrently,
			&w.NodeID,
			&w.ChecksResources,
		)
		if err != nil {
			return nil, mapPgError(err)
		}
		w.Status = domain.WorkerStatus(statusStr)
		workers = append(workers, &w)
	}
	if err := rows.Err(); err != nil {
		return nil, mapPgError(err)
	}
	return workers, nil
}

// ReapStaleWorkers transitions HEALTHY workers whose last_heartbeat_at is older than olderThan
// to UNHEALTHY using database time. Returns reaped worker IDs.
func (r *Repository) ReapStaleWorkers(ctx context.Context, olderThan time.Duration) ([]string, error) {
	defer r.observe("ReapStaleWorkers", time.Now())
	query := `
		UPDATE workers
		SET status = 'UNHEALTHY'
		WHERE status = 'HEALTHY'
		  AND last_heartbeat_at < (clock_timestamp() - make_interval(secs => $1::double precision))
		RETURNING id;
	`
	rows, err := r.pool.Query(ctx, query, olderThan.Seconds())
	if err != nil {
		return nil, mapPgError(err)
	}
	defer rows.Close()

	var reaped []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, mapPgError(err)
		}
		reaped = append(reaped, id)
	}
	if err := rows.Err(); err != nil {
		return nil, mapPgError(err)
	}
	return reaped, nil
}

// SubmitJob atomically inserts a job and records its initial lifecycle audit events.
func (r *Repository) SubmitJob(ctx context.Context, job *domain.Job) error {
	defer r.observe("SubmitJob", time.Now())
	if job == nil || job.ID == "" {
		return domain.ErrInvalidRequest
	}
	if err := validateRequirements(job); err != nil {
		return err
	}

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return mapPgError(err)
	}
	defer tx.Rollback(ctx)

	r.limitsMu.RLock()
	clientMax := r.clientMaxOpenJobs
	globalMax := r.globalMaxOpenJobs
	r.limitsMu.RUnlock()

	if job.OwnerClientID != nil && clientMax > 0 {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, ClientOpenJobLockID(*job.OwnerClientID)); err != nil {
			return mapPgError(err)
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM jobs WHERE owner_client_id = $1 AND state NOT IN ('SUCCEEDED', 'FAILED', 'CANCELLED')`, *job.OwnerClientID).Scan(&n); err != nil {
			return mapPgError(err)
		}
		if n >= clientMax {
			return storage.ErrQueueLimit
		}
	}
	if globalMax > 0 {
		// Global open-job count is checked inside the insert transaction without a global lock;
		// concurrent submits can overshoot by at most the number of submits in flight.
		var n int
		if err := tx.QueryRow(ctx, countGlobalOpenJobsSQL).Scan(&n); err != nil {
			return mapPgError(err)
		}
		if n >= globalMax {
			return storage.ErrQueueFull
		}
	}

	jobQuery := `
		INSERT INTO jobs (id, task_type, payload, state, max_attempts, timeout_seconds, created_at, updated_at,
		                  req_memory_mb, req_os, req_arch,
		                  unplaceable_since, unplaceable_reason, unplaceable_detail, unplaceable_episode_at, waiting_since,
		                  owner_client_id)
		VALUES ($1, $2, $3, $4, $5, $6,
			COALESCE(NULLIF($7, '0001-01-01 00:00:00+00'::timestamptz), CURRENT_TIMESTAMP),
			COALESCE(NULLIF($8, '0001-01-01 00:00:00+00'::timestamptz), CURRENT_TIMESTAMP),
			$9, $10, $11, $12, $13, $14, $15, $16, $17
		);
	`
	_, err = tx.Exec(ctx, jobQuery, append([]any{
		job.ID,
		job.TaskType,
		job.Payload,
		string(job.State),
		job.MaxAttempts,
		job.TimeoutSeconds,
		job.CreatedAt,
		job.UpdatedAt,
	}, append(submitPlacementArgs(job), job.OwnerClientID)...)...)
	if err != nil {
		return mapPgError(err)
	}
	if err := r.submitPlacementTx(ctx, tx, job); err != nil {
		return err
	}

	// Record EventJobSubmitted
	submittedDetails, _ := json.Marshal(storage.ActorClientDetails(ctx, map[string]any{
		"task_type": job.TaskType,
		"state":     string(job.State),
	}))
	eventQuery := `
		INSERT INTO job_events (job_id, event_type, details, created_at)
		VALUES ($1, $2, $3, clock_timestamp());
	`
	_, err = tx.Exec(ctx, eventQuery, job.ID, domain.JobEventSubmitted, submittedDetails)
	if err != nil {
		return mapPgError(err)
	}

	// Record EventJobQueued if queued
	if job.State == domain.StateQueued {
		_, err = tx.Exec(ctx, eventQuery, job.ID, domain.JobEventQueued, []byte("{}"))
		if err != nil {
			return mapPgError(err)
		}
	}
	if job.TaskType == storage.ContainerTaskType {
		if err := insertAudit(ctx, tx, storage.ContainerAudit(ctx, job)); err != nil {
			return err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return mapPgError(err)
	}
	return nil
}

// DispatchJob atomically locks the job and worker rows in strict order (jobs -> workers -> attempts),
// checks dispatch preconditions in exact precedence, generates a secure lease token, transitions the job
// to RUNNING, and returns the attempt with the raw lease token populated once.
//
// Precondition Error Precedence (strictly matching InMemoryRepository):
//  1. Job existence (ErrJobNotFound)
//  2. Job state == QUEUED (ErrJobNotQueued)
//  3. Worker existence (ErrWorkerNotFound)
//  4. Worker status == HEALTHY (ErrWorkerUnhealthy)
//  5. Worker supports task type (ErrWorkerTaskUnsupported)
//  6. Worker has capacity derived from active attempts (ErrWorkerNoCapacity)
//  7. At most one active attempt (ErrInvalidRequest)
func (r *Repository) DispatchJob(ctx context.Context, jobID string, workerID string) (*domain.Attempt, error) {
	defer r.observe("DispatchJob", time.Now())
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer tx.Rollback(ctx)

	// Step 1: Lock Job row FOR UPDATE
	jobLockQuery := `
		SELECT task_type, state, (not_before IS NULL OR not_before <= clock_timestamp())
		FROM jobs
		WHERE id = $1
		FOR UPDATE;
	`
	var taskType string
	var jobState string
	var notBeforeReached bool
	err = tx.QueryRow(ctx, jobLockQuery, jobID).Scan(&taskType, &jobState, &notBeforeReached)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrJobNotFound
		}
		return nil, mapPgError(err)
	}
	// Dispatchable: QUEUED, or RETRYING once its not_before backoff time has been reached.
	if jobState != string(domain.StateQueued) && !(jobState == string(domain.StateRetrying) && notBeforeReached) {
		return nil, domain.ErrJobNotQueued
	}
	if err := domain.ValidateJobTransition(domain.JobState(jobState), domain.StateRunning); err != nil {
		return nil, err
	}

	// Step 2: Lock Worker row FOR UPDATE
	workerLockQuery := `
		SELECT total_slots, status, supported_tasks
		FROM workers
		WHERE id = $1
		FOR UPDATE;
	`
	var (
		totalSlots     int
		workerStatus   string
		supportedTasks []string
	)
	err = tx.QueryRow(ctx, workerLockQuery, workerID).Scan(&totalSlots, &workerStatus, &supportedTasks)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrWorkerNotFound
		}
		return nil, mapPgError(err)
	}
	if workerStatus != string(domain.WorkerStatusHealthy) {
		return nil, domain.ErrWorkerUnhealthy
	}

	// Step 3: Check task support
	taskSupported := false
	for _, st := range supportedTasks {
		if st == taskType {
			taskSupported = true
			break
		}
	}
	if !taskSupported {
		return nil, domain.ErrWorkerTaskUnsupported
	}

	// Step 4: Check worker capacity from active attempts (PENDING or RUNNING)
	var activeWorkerAttempts int
	capQuery := `
		SELECT COUNT(*)
		FROM attempts
		WHERE worker_id = $1 AND state IN ('PENDING', 'RUNNING');
	`
	if err := tx.QueryRow(ctx, capQuery, workerID).Scan(&activeWorkerAttempts); err != nil {
		return nil, mapPgError(err)
	}
	if totalSlots-activeWorkerAttempts <= 0 {
		return nil, domain.ErrWorkerNoCapacity
	}

	// Step 5: Check invariant: at most one active attempt for this job
	var activeJobAttempts int
	jobAttQuery := `
		SELECT COUNT(*)
		FROM attempts
		WHERE job_id = $1 AND state IN ('PENDING', 'RUNNING');
	`
	if err := tx.QueryRow(ctx, jobAttQuery, jobID).Scan(&activeJobAttempts); err != nil {
		return nil, mapPgError(err)
	}
	if activeJobAttempts > 0 {
		return nil, domain.ErrInvalidRequest
	}

	// Step 6: Derive monotonic attempt number
	var nextAttemptNo int
	attNoQuery := `
		SELECT COALESCE(MAX(attempt_no), 0) + 1
		FROM attempts
		WHERE job_id = $1;
	`
	if err := tx.QueryRow(ctx, attNoQuery, jobID).Scan(&nextAttemptNo); err != nil {
		return nil, mapPgError(err)
	}

	// Step 7: Generate cryptographic lease token and attempt ID
	rawLeaseToken, err := domain.NewLeaseToken()
	if err != nil {
		return nil, fmt.Errorf("failed to generate secure lease token: %w", err)
	}
	tokenHash := domain.HashLeaseToken(rawLeaseToken)
	attemptID := fmt.Sprintf("att_%s_%d", jobID, nextAttemptNo)

	// Step 8: Insert attempt row
	insertAttemptQuery := `
		INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, started_at, lease_expires_at,
		                      node_id, demand_memory_mb)
		VALUES ($1, $2, $3, $4, $5, 'RUNNING', CURRENT_TIMESTAMP,
		        clock_timestamp() + make_interval(secs => $6::double precision),
		        (SELECT CASE WHEN j.req_memory_mb IS NOT NULL OR j.req_os IS NOT NULL OR j.req_arch IS NOT NULL THEN w.node_id END
		         FROM jobs j, workers w WHERE j.id = $2 AND w.id = $4),
		        (SELECT j.req_memory_mb FROM jobs j WHERE j.id = $2))
		RETURNING started_at, lease_expires_at;
	`
	var startedAt, leaseExpiresAt time.Time
	err = tx.QueryRow(ctx, insertAttemptQuery,
		attemptID,
		jobID,
		nextAttemptNo,
		workerID,
		tokenHash,
		r.leaseDuration.Seconds(),
	).Scan(&startedAt, &leaseExpiresAt)
	if err != nil {
		return nil, mapPgError(err)
	}

	// Step 9: Transition job to RUNNING (a RETRYING job leaves its backoff gate). The reservation
	// columns are cleared in the same statement (ADR-0017 Section 1.1; chk_jobs_assignment_shape).
	updateJobQuery := `
		UPDATE jobs
		SET state = 'RUNNING', current_attempt_id = $2, not_before = NULL, updated_at = CURRENT_TIMESTAMP,
		    assigned_worker_id = NULL, assigned_at = NULL, assignment_expires_at = NULL, assignment_lapses = 0,
		    assigned_node_id = NULL,
		    unplaceable_since = NULL, unplaceable_reason = NULL, unplaceable_detail = NULL, unplaceable_episode_at = NULL,
		    waiting_since = CASE WHEN req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL THEN clock_timestamp() ELSE waiting_since END
		WHERE id = $1;
	`
	if _, err := tx.Exec(ctx, updateJobQuery, jobID, attemptID); err != nil {
		return nil, mapPgError(err)
	}

	// Step 10: Record EventJobDispatched audit event with honest FIFO pull details
	dispatchDetails, _ := json.Marshal(map[string]any{
		"worker_id":  workerID,
		"attempt_no": nextAttemptNo,
		"policy":     "fifo_pull",
		"reason":     "claimed by polling worker with capacity",
	})
	fromState := jobState
	toState := "RUNNING"
	insertEventQuery := `
		INSERT INTO job_events (job_id, attempt_id, event_type, from_state, to_state, details, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, clock_timestamp());
	`
	_, err = tx.Exec(ctx, insertEventQuery,
		jobID,
		attemptID,
		domain.JobEventDispatched,
		fromState,
		toState,
		dispatchDetails,
	)
	if err != nil {
		return nil, mapPgError(err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, mapPgError(err)
	}

	// Return attempt to worker with raw token populated once
	retAttempt := domain.Attempt{
		ID:             attemptID,
		JobID:          jobID,
		AttemptNo:      nextAttemptNo,
		WorkerID:       workerID,
		LeaseToken:     rawLeaseToken,
		LeaseTokenHash: tokenHash,
		State:          domain.AttemptRunning,
		StartedAt:      startedAt,
		LeaseExpiresAt: &leaseExpiresAt,
	}
	return &retAttempt, nil
}

// DispatchNextJob atomically selects the next eligible QUEUED job matching the worker's supported tasks,
// locks it and the worker row following strict deadlock-free lock ordering (jobs -> workers -> attempts),
// transitions the job to RUNNING, creates an attempt, and records an audit event.
//
// Deadlock Prevention Lock Order:
//  1. Unlocked pre-check of worker (worker_capacity) to preserve error precedence (SEC-002) without taking locks.
//  2. Begin transaction and lock candidate job row FOR UPDATE SKIP LOCKED.
//  3. Lock worker row FOR UPDATE (jobs row is already locked, preserving jobs -> workers hierarchy).
//  4. Re-check worker health and capacity under lock. If recheck fails, transaction rolls back.
//  5. Insert attempt and update job.
//
// Precondition Error Precedence (strictly matching InMemoryRepository):
//  1. Worker existence (ErrWorkerNotFound)
//  2. Worker status == HEALTHY (ErrWorkerUnhealthy)
//  3. Worker has available capacity (ErrWorkerNoCapacity)
//  4. Eligible job exists (ErrNoQueuedJobs)
func (r *Repository) DispatchNextJob(ctx context.Context, workerID string) (*domain.Job, *domain.Attempt, error) {
	defer r.observe("DispatchNextJob", time.Now())
	// Step 1: Unlocked pre-check of worker to preserve error precedence (SEC-002)
	const workerPreCheckQuery = `
		SELECT status, available_slots, supported_tasks
		FROM worker_capacity
		WHERE id = $1;
	`
	var (
		statusStr      string
		availableSlots int
		supportedTasks []string
	)
	err := r.pool.QueryRow(ctx, workerPreCheckQuery, workerID).Scan(
		&statusStr,
		&availableSlots,
		&supportedTasks,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, domain.ErrWorkerNotFound
		}
		return nil, nil, mapPgError(err)
	}
	if statusStr != string(domain.WorkerStatusHealthy) {
		return nil, nil, domain.ErrWorkerUnhealthy
	}
	if availableSlots <= 0 {
		return nil, nil, domain.ErrWorkerNoCapacity
	}

	// Step 2: Begin transaction
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, nil, mapPgError(err)
	}
	defer tx.Rollback(ctx)

	// Step 3: SELECT next eligible QUEUED job FOR UPDATE SKIP LOCKED
	// Lock candidate job row FIRST to adhere to jobs -> workers lock order.
	// The bounded, statically filtered scan of ADR-0023 Section 3.6 (INV-12r): at most B candidates
	// in created_at, id order, locked one at a time with SKIP LOCKED, admission (rules 0 to 6) for
	// this worker, assignment columns ignored (INV-12). Jobs without requirements pass rule 0, so the
	// oldest dispatchable job not locked elsewhere is claimed, as before.
	ps := r.placementSettings()
	c, err := r.claimScanTx(ctx, tx, workerID, supportedTasks, claimScanArgs{
		fifo: true, memory: ps.Memory, cooldown: ps.Cooldown, workerTimeout: ps.WorkerTimeout, limit: ps.BatchLimit,
	})
	if err != nil {
		return nil, nil, err
	}
	job, jobState := c.job, c.state
	job.State = domain.JobState(jobState)
	fromJobState := jobState
	if err := domain.ValidateJobTransition(job.State, domain.StateRunning); err != nil {
		return nil, nil, err
	}

	// Step 4: Lock Worker row FOR UPDATE (jobs is already locked)
	const workerLockQuery = `
		SELECT total_slots, status, supported_tasks, node_id
		FROM workers
		WHERE id = $1
		FOR UPDATE;
	`
	var (
		totalSlots           int
		workerStatus         string
		lockedSupportedTasks []string
		lockedNode           *string
	)
	err = tx.QueryRow(ctx, workerLockQuery, workerID).Scan(&totalSlots, &workerStatus, &lockedSupportedTasks, &lockedNode)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, nil, domain.ErrWorkerNotFound
		}
		return nil, nil, mapPgError(err)
	}
	if workerStatus != string(domain.WorkerStatusHealthy) {
		return nil, nil, domain.ErrWorkerUnhealthy
	}

	// Re-verify that worker supports this candidate job's task type
	taskSupported := false
	for _, st := range lockedSupportedTasks {
		if st == job.TaskType {
			taskSupported = true
			break
		}
	}
	if !taskSupported {
		return nil, nil, domain.ErrWorkerTaskUnsupported
	}
	if c.checkNode && !sameNode(c.node, lockedNode) {
		return nil, nil, domain.ErrNoQueuedJobs // re-registered to another node since the scan
	}

	// Step 5: Re-check worker capacity under lock
	var activeWorkerAttempts int
	const capQuery = `
		SELECT COUNT(*)
		FROM attempts
		WHERE worker_id = $1 AND state IN ('PENDING', 'RUNNING');
	`
	if err := tx.QueryRow(ctx, capQuery, workerID).Scan(&activeWorkerAttempts); err != nil {
		return nil, nil, mapPgError(err)
	}
	if totalSlots-activeWorkerAttempts <= 0 {
		return nil, nil, domain.ErrWorkerNoCapacity
	}

	// Step 6: Check invariant: at most one active attempt for this job
	var activeJobAttempts int
	const jobAttQuery = `
		SELECT COUNT(*)
		FROM attempts
		WHERE job_id = $1 AND state IN ('PENDING', 'RUNNING');
	`
	if err := tx.QueryRow(ctx, jobAttQuery, job.ID).Scan(&activeJobAttempts); err != nil {
		return nil, nil, mapPgError(err)
	}
	if activeJobAttempts > 0 {
		return nil, nil, domain.ErrInvalidRequest
	}

	// Step 7: Derive monotonic attempt number (max existing attempt_no + 1)
	var nextAttemptNo int
	const attNoQuery = `
		SELECT COALESCE(MAX(attempt_no), 0) + 1
		FROM attempts
		WHERE job_id = $1;
	`
	if err := tx.QueryRow(ctx, attNoQuery, job.ID).Scan(&nextAttemptNo); err != nil {
		return nil, nil, mapPgError(err)
	}

	// Step 8: Generate cryptographic lease token and attempt ID
	rawLeaseToken, err := domain.NewLeaseToken()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to generate secure lease token: %w", err)
	}
	tokenHash := domain.HashLeaseToken(rawLeaseToken)
	attemptID := fmt.Sprintf("att_%s_%d", job.ID, nextAttemptNo)

	// Step 9: Insert attempt row
	const insertAttemptQuery = `
		INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, started_at, lease_expires_at,
		                      node_id, demand_memory_mb)
		VALUES ($1, $2, $3, $4, $5, 'RUNNING', clock_timestamp(),
		        clock_timestamp() + make_interval(secs => $6::double precision),
		        $7, (SELECT j.req_memory_mb FROM jobs j WHERE j.id = $2))
		RETURNING started_at, lease_expires_at;
	`
	var startedAt, leaseExpiresAt time.Time
	err = tx.QueryRow(ctx, insertAttemptQuery,
		attemptID,
		job.ID,
		nextAttemptNo,
		workerID,
		tokenHash,
		r.leaseDuration.Seconds(),
		c.node,
	).Scan(&startedAt, &leaseExpiresAt)
	if err != nil {
		return nil, nil, mapPgError(err)
	}

	// Step 10: Transition job to RUNNING (a RETRYING job leaves its backoff gate). fifo_pull ignores
	// any reservation (ADR-0017 INV-12) and clears it in the same statement, with the lapse count,
	// so a policy switch cannot leave a reservation on a RUNNING job (Section 5.2).
	const updateJobQuery = `
		UPDATE jobs
		SET state = 'RUNNING', current_attempt_id = $2, not_before = NULL, updated_at = clock_timestamp(),
		    assigned_worker_id = NULL, assigned_at = NULL, assignment_expires_at = NULL, assignment_lapses = 0,
		    assigned_node_id = NULL,
		    unplaceable_since = NULL, unplaceable_reason = NULL, unplaceable_detail = NULL, unplaceable_episode_at = NULL,
		    waiting_since = CASE WHEN req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL THEN clock_timestamp() ELSE waiting_since END
		WHERE id = $1;
	`
	if _, err := tx.Exec(ctx, updateJobQuery, job.ID, attemptID); err != nil {
		return nil, nil, mapPgError(err)
	}

	// Step 11: Record EventJobDispatched audit event with honest FIFO pull details
	dispatchDetails, _ := json.Marshal(map[string]any{
		"worker_id":  workerID,
		"attempt_no": nextAttemptNo,
		"policy":     "fifo_pull",
		"reason":     "claimed by polling worker with capacity",
	})
	fromState := fromJobState
	toState := "RUNNING"
	const insertEventQuery = `
		INSERT INTO job_events (job_id, attempt_id, event_type, from_state, to_state, details, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, clock_timestamp());
	`
	_, err = tx.Exec(ctx, insertEventQuery,
		job.ID,
		attemptID,
		domain.JobEventDispatched,
		fromState,
		toState,
		dispatchDetails,
	)
	if err != nil {
		return nil, nil, mapPgError(err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, nil, mapPgError(err)
	}

	job.State = domain.StateRunning
	job.CurrentAttemptID = attemptID
	job.UpdatedAt = startedAt

	attempt := domain.Attempt{
		ID:             attemptID,
		JobID:          job.ID,
		AttemptNo:      nextAttemptNo,
		WorkerID:       workerID,
		LeaseToken:     rawLeaseToken,
		LeaseTokenHash: tokenHash,
		State:          domain.AttemptRunning,
		StartedAt:      startedAt,
		LeaseExpiresAt: &leaseExpiresAt,
		NodeID:         c.node,
		DemandMemoryMB: claimDemand(job.Requirements),
	}
	return &job, &attempt, nil
}

// CommitAttempt validates the commit, updates the attempt, sets the job terminal state,
// inserts the terminal result, and logs the audit events, all in a single transaction.
//
// ADR-0025 Section 6.6: before the job row is locked, checkAttemptCredentials rejects an attempt
// that is unknown or of another job, a wrong token (ErrStaleAttempt) and a wrong worker
// (ErrWorkerMismatch). Then rejections are evaluated in the order of ADR-0014 / protocol 6.3: terminal job
// (ErrJobAlreadyTerminal), swept attempt (ErrLeaseExpired), then superseded attempt, non-RUNNING
// attempt or wrong token (ErrStaleAttempt), then wrong worker (ErrWorkerMismatch). An attempt
// whose lease has passed but which is still RUNNING is accepted (accept-until-swept).
func (r *Repository) CommitAttempt(ctx context.Context, jobID, attemptID, leaseToken, workerID string, outcome domain.AttemptOutcome, backoff domain.BackoffFunc) (*domain.Job, error) {
	defer r.observe("CommitAttempt", time.Now())
	// ADR-0025 Section 6.6: attempt, token and worker are checked before the job row is locked.
	if err := r.checkAttemptCredentials(ctx, jobID, attemptID, leaseToken, workerID); err != nil {
		return nil, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer tx.Rollback(ctx)

	// Step 1: Lock Job row FOR UPDATE
	jobQuery := `
		SELECT id, task_type, payload, state, max_attempts, timeout_seconds, current_attempt_id, created_at, updated_at
		FROM jobs
		WHERE id = $1
		FOR UPDATE;
	`
	var (
		job              domain.Job
		jobStateStr      string
		currentAttemptID *string
	)
	err = tx.QueryRow(ctx, jobQuery, jobID).Scan(
		&job.ID,
		&job.TaskType,
		&job.Payload,
		&jobStateStr,
		&job.MaxAttempts,
		&job.TimeoutSeconds,
		&currentAttemptID,
		&job.CreatedAt,
		&job.UpdatedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrJobNotFound
		}
		return nil, mapPgError(err)
	}
	job.State = domain.JobState(jobStateStr)
	if job.State.IsTerminal() {
		// SEC-022: the rejection must still close a RUNNING attempt and free its slot, so the
		// cleanup is committed in this transaction before the error is returned.
		if err := rejectTerminalCommit(ctx, tx, &job, currentAttemptID, attemptID, workerID); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, mapPgError(err)
		}
		return nil, domain.ErrJobAlreadyTerminal
	}

	// ADR-0014 / protocol 6.3 evaluation order: after the terminal-job check, an attempt of this
	// job that the sweeper marked LOST is LEASE_EXPIRED, even when it was also superseded or the
	// token is wrong. Only an attempt of this job is examined (and locked), so a foreign attempt
	// ID discloses and records nothing. As with the terminal-job rejection, the diagnostic event
	// is committed before the error is returned.
	var namedAttemptState string
	err = tx.QueryRow(ctx, `SELECT state FROM attempts WHERE id = $1 AND job_id = $2 FOR UPDATE;`, attemptID, jobID).Scan(&namedAttemptState)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, mapPgError(err)
	}
	if err == nil && namedAttemptState == string(domain.AttemptLost) {
		if err := recordLateResult(ctx, tx, jobID, attemptID, workerID); err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, mapPgError(err)
		}
		return nil, domain.ErrLeaseExpired
	}

	if currentAttemptID == nil || *currentAttemptID != attemptID {
		return nil, domain.ErrStaleAttempt
	}
	job.CurrentAttemptID = *currentAttemptID

	// Step 2: Lock Attempt row FOR UPDATE
	attemptQuery := `
		SELECT id, job_id, attempt_no, worker_id, lease_token_hash, state, started_at
		FROM attempts
		WHERE id = $1
		FOR UPDATE;
	`
	var (
		attID          string
		attJobID       string
		attNo          int
		attWorkerID    string
		leaseTokenHash string
		attStateStr    string
		startedAt      time.Time
	)
	err = tx.QueryRow(ctx, attemptQuery, attemptID).Scan(
		&attID,
		&attJobID,
		&attNo,
		&attWorkerID,
		&leaseTokenHash,
		&attStateStr,
		&startedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrAttemptNotFound
		}
		return nil, mapPgError(err)
	}

	if attStateStr != string(domain.AttemptRunning) {
		return nil, domain.ErrStaleAttempt
	}

	// Constant-time hash comparison in Go to prevent timing leaks
	providedHash := domain.HashLeaseToken(leaseToken)
	if subtle.ConstantTimeCompare([]byte(leaseTokenHash), []byte(providedHash)) != 1 {
		return nil, domain.ErrStaleAttempt
	}

	if attWorkerID != workerID {
		return nil, &domain.WorkerMismatchError{
			AssignedWorker:  attWorkerID,
			ReportingWorker: workerID,
		}
	}

	// Step 3: Validate the reported class and decide the outcome (domain.ResolveFailure). Nothing
	// has been written yet, so a rejection here leaves the job and the attempt untouched.
	failed := domain.IsFailedOutcome(outcome)
	class, err := domain.NormalizeWorkerErrorClass(outcome.ErrorClassification, failed)
	if err != nil {
		return nil, err
	}
	var resolution domain.FailureResolution
	used := attNo
	if failed {
		// ADR-0023 Section 7.2: the budget and the backoff count used attempts (attempt_no minus declines).
		declined, err := declinedCountTx(ctx, tx, jobID)
		if err != nil {
			return nil, err
		}
		used = domain.UsedAttempts(attNo, declined)
		resolution = domain.ResolveFailure(job.State, class, used, job.MaxAttempts)
		if resolution.Retry && backoff == nil {
			return nil, fmt.Errorf("%w: a retryable failure needs a backoff function", domain.ErrInvalidRequest)
		}
	}
	var (
		targetAttemptState domain.AttemptState
		targetJobState     domain.JobState
		jobEventType       domain.JobEventType
	)
	switch {
	case !failed:
		targetAttemptState, targetJobState, jobEventType = domain.AttemptCompleted, domain.StateSucceeded, domain.JobEventCompleted
	case resolution.Retry:
		targetAttemptState, targetJobState, jobEventType = domain.AttemptFailed, domain.StateRetrying, domain.JobEventRetrying
	case resolution.JobState == domain.StateCancelled:
		targetAttemptState, targetJobState, jobEventType = domain.AttemptFailed, domain.StateCancelled, domain.JobEventCancelled
	default:
		targetAttemptState, targetJobState, jobEventType = domain.AttemptFailed, domain.StateFailed, domain.JobEventFailed
	}
	if err := domain.ValidateJobTransition(job.State, targetJobState); err != nil {
		return nil, err
	}

	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp();`).Scan(&now); err != nil {
		return nil, mapPgError(err)
	}
	details := map[string]any{"worker_id": workerID, "exit_code": outcome.ExitCode}
	if failed {
		details["error_class"] = string(class)
		details["attempt_no"] = attNo
	}
	var notBefore *time.Time
	if resolution.Retry {
		delay := max(backoff(used), 0)
		nb := now.Add(delay)
		notBefore = &nb
		details["not_before"] = nb.UTC().Format(time.RFC3339Nano)
		details["backoff_seconds"] = delay.Seconds()
	} else if resolution.Exhausted {
		details["error"] = "max attempts exhausted"
	}

	// Step 4: Update attempt
	var classCol *string
	if class != "" {
		c := string(class)
		classCol = &c
	}
	updateAttemptQuery := `
		UPDATE attempts
		SET state = $1, finished_at = $2, exit_code = $3, output = $4, error = $5, error_class = $6
		WHERE id = $7;
	`
	_, err = tx.Exec(ctx, updateAttemptQuery,
		string(targetAttemptState),
		now,
		outcome.ExitCode,
		outcome.Output,
		outcome.Error,
		classCol,
		attemptID,
	)
	if err != nil {
		return nil, mapPgError(err)
	}

	// Step 5: Update job (not_before is set only for RETRYING and cleared otherwise)
	fromState := string(job.State)
	toState := string(targetJobState)
	updateJobQuery := `
		UPDATE jobs
		SET state = $1, not_before = $2, updated_at = $3
		WHERE id = $4
		RETURNING updated_at;
	`
	var updatedAt time.Time
	err = tx.QueryRow(ctx, updateJobQuery, toState, notBefore, now, jobID).Scan(&updatedAt)
	if err != nil {
		return nil, mapPgError(err)
	}
	job.State = targetJobState
	job.UpdatedAt = updatedAt
	job.NotBefore = notBefore
	if resolution.Retry {
		if err := markWaitingTx(ctx, tx, jobID); err != nil {
			return nil, err
		}
	}

	// Step 6: Insert into results table. A RETRYING job has no result yet: the table holds one row
	// per job, written when the job reaches a terminal state.
	if !resolution.Retry {
		insertResultQuery := `
			INSERT INTO results (job_id, attempt_id, exit_code, output, error, committed_at)
			VALUES ($1, $2, $3, $4, $5, $6);
		`
		_, err = tx.Exec(ctx, insertResultQuery,
			jobID,
			attemptID,
			outcome.ExitCode,
			outcome.Output,
			outcome.Error,
			now,
		)
		if err != nil {
			return nil, mapPgError(err)
		}

		job.Result = &domain.Result{
			ExitCode: outcome.ExitCode,
			Output:   outcome.Output,
			Error:    outcome.Error,
		}
	}

	// Step 7: Record audit event
	detailsJSON, err := json.Marshal(details)
	if err != nil {
		return nil, err
	}
	insertEventQuery := `
		INSERT INTO job_events (job_id, attempt_id, event_type, from_state, to_state, details, created_at)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7);
	`
	_, err = tx.Exec(ctx, insertEventQuery,
		jobID,
		attemptID,
		string(jobEventType),
		fromState,
		toState,
		string(detailsJSON),
		now,
	)
	if err != nil {
		return nil, mapPgError(err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, mapPgError(err)
	}

	return &job, nil
}

// rejectTerminalCommit performs the SEC-022 cleanup for a commit that hit an already-terminal
// job, inside the caller's transaction (job row already locked FOR UPDATE). It closes the named
// attempt only while that attempt is still RUNNING and is the job's current attempt (CANCELLED
// if the job is CANCELLED, otherwise LOST), which frees the worker slot in worker_capacity, and
// records at most one DIAGNOSTIC_LATE_RESULT event per attempt (bounded by the unique index). An attempt that is already
// COMPLETED, FAILED, CANCELLED or LOST is never modified, and an attempt ID that does not belong
// to the job records nothing. Lock order is jobs, then attempts, then job_events.
func rejectTerminalCommit(ctx context.Context, tx pgx.Tx, job *domain.Job, currentAttemptID *string, attemptID, reportingWorker string) error {
	var attJobID, attState string
	err := tx.QueryRow(ctx, `SELECT job_id, state FROM attempts WHERE id = $1 FOR UPDATE;`, attemptID).Scan(&attJobID, &attState)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		return mapPgError(err)
	}
	if attJobID != job.ID {
		return nil
	}

	if attState == string(domain.AttemptRunning) && currentAttemptID != nil && *currentAttemptID == attemptID {
		closedState := domain.AttemptLost
		if job.State == domain.StateCancelled {
			closedState = domain.AttemptCancelled
		}
		_, err = tx.Exec(ctx, `UPDATE attempts SET state = $1, finished_at = CURRENT_TIMESTAMP WHERE id = $2;`, string(closedState), attemptID)
		if err != nil {
			return mapPgError(err)
		}
	}

	return recordLateResult(ctx, tx, job.ID, attemptID, reportingWorker)
}

// recordLateResult records a DIAGNOSTIC_LATE_RESULT event for a commit that was rejected. The
// partial unique index idx_job_events_unique_diagnostic_late_result bounds it to one event per
// (job, attempt); ON CONFLICT DO NOTHING makes every further rejection a no-op, so unauthenticated
// callers cannot grow job_events (SEC-004). The caller has established that the attempt belongs
// to the job.
func recordLateResult(ctx context.Context, tx pgx.Tx, jobID, attemptID, reportingWorker string) error {
	details, err := json.Marshal(map[string]any{
		"attempt_id":       attemptID,
		"reporting_worker": reportingWorker,
		"rejected":         true,
	})
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO job_events (job_id, attempt_id, event_type, details, created_at)
		VALUES ($1, $2, 'DIAGNOSTIC_LATE_RESULT', $3::jsonb, clock_timestamp())
		ON CONFLICT (job_id, (details->>'attempt_id')) WHERE event_type = 'DIAGNOSTIC_LATE_RESULT' DO NOTHING;`,
		jobID, attemptID, string(details),
	)
	if err != nil {
		return mapPgError(err)
	}
	return nil
}

// CancelJob atomically cancels a queued, retrying or running job and logs the corresponding audit
// event. A duplicate cancel on a CANCEL_REQUESTED job is an idempotent no-op (SEC-022): the job is
// returned unchanged under the row lock, with no state transition and no audit event.
func (r *Repository) CancelJob(ctx context.Context, jobID string) (*domain.Job, error) {
	defer r.observe("CancelJob", time.Now())
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer tx.Rollback(ctx)

	jobQuery := `
		SELECT id, task_type, payload, state, max_attempts, timeout_seconds, current_attempt_id, created_at, updated_at,
		       not_before, cancel_requested_at
		FROM jobs
		WHERE id = $1
		FOR UPDATE;
	`
	var (
		job              domain.Job
		jobStateStr      string
		currentAttemptID *string
	)
	err = tx.QueryRow(ctx, jobQuery, jobID).Scan(
		&job.ID,
		&job.TaskType,
		&job.Payload,
		&jobStateStr,
		&job.MaxAttempts,
		&job.TimeoutSeconds,
		&currentAttemptID,
		&job.CreatedAt,
		&job.UpdatedAt,
		&job.NotBefore,
		&job.CancelRequestedAt,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrJobNotFound
		}
		return nil, mapPgError(err)
	}
	job.State = domain.JobState(jobStateStr)
	if currentAttemptID != nil {
		job.CurrentAttemptID = *currentAttemptID
	}

	if job.State.IsTerminal() {
		return nil, domain.ErrJobAlreadyTerminal
	}
	if job.State == domain.StateCancelRequested {
		return &job, nil
	}

	fromState := job.State
	var targetState domain.JobState
	var eventType domain.JobEventType

	if job.State == domain.StateRunning {
		targetState = domain.StateCancelRequested
		eventType = domain.JobEventCancelRequested
	} else {
		// QUEUED and RETRYING cancel immediately.
		targetState = domain.StateCancelled
		eventType = domain.JobEventCancelled
	}

	// A first cancel of a RUNNING job stamps cancel_requested_at; an immediate cancel of a
	// QUEUED or RETRYING job clears the retry gate (not_before) and any reservation, in the same
	// statement (ADR-0017 D10, Section 1.6). A RUNNING job has no reservation to clear.
	updateJobQuery := `
		UPDATE jobs
		SET state = $1, updated_at = CURRENT_TIMESTAMP, not_before = NULL,
		    assigned_worker_id = NULL, assigned_at = NULL, assignment_expires_at = NULL, assigned_node_id = NULL
		WHERE id = $2
		RETURNING updated_at;
	`
	if targetState == domain.StateCancelRequested {
		updateJobQuery = `
		UPDATE jobs
		SET state = $1, updated_at = CURRENT_TIMESTAMP, cancel_requested_at = CURRENT_TIMESTAMP
		WHERE id = $2
		RETURNING updated_at;
	`
	}
	var updatedAt time.Time
	err = tx.QueryRow(ctx, updateJobQuery, string(targetState), jobID).Scan(&updatedAt)
	if err != nil {
		return nil, mapPgError(err)
	}
	job.State = targetState
	job.UpdatedAt = updatedAt
	job.NotBefore = nil
	if targetState == domain.StateCancelRequested {
		job.CancelRequestedAt = &updatedAt
	}

	insertEventQuery := `
		INSERT INTO job_events (job_id, attempt_id, event_type, from_state, to_state, details, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, clock_timestamp());
	`
	var attemptIDParam *string
	if job.CurrentAttemptID != "" {
		attemptIDParam = &job.CurrentAttemptID
	}
	cancelDetails := []byte("{}") // the column default, as before V3-2f
	if d := storage.ActorClientDetails(ctx, nil); d != nil {
		cancelDetails, _ = json.Marshal(d)
	}
	_, err = tx.Exec(ctx, insertEventQuery,
		jobID,
		attemptIDParam,
		eventType,
		string(fromState),
		string(targetState),
		cancelDetails,
	)
	if err != nil {
		return nil, mapPgError(err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, mapPgError(err)
	}

	return &job, nil
}

// ListEventsByJob retrieves all audit events for a job in chronological order.
func (r *Repository) ListEventsByJob(ctx context.Context, jobID string) ([]*domain.JobEvent, error) {
	defer r.observe("ListEventsByJob", time.Now())
	query := `
		SELECT id, job_id, attempt_id, event_type, from_state, to_state, details, created_at
		FROM job_events
		WHERE job_id = $1
		ORDER BY id ASC;
	`
	rows, err := r.pool.Query(ctx, query, jobID)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer rows.Close()

	var events []*domain.JobEvent
	for rows.Next() {
		var (
			event        domain.JobEvent
			eventTypeStr string
			fromStateStr *string
			toStateStr   *string
			detailsRaw   []byte
		)
		err := rows.Scan(
			&event.ID,
			&event.JobID,
			&event.AttemptID,
			&eventTypeStr,
			&fromStateStr,
			&toStateStr,
			&detailsRaw,
			&event.CreatedAt,
		)
		if err != nil {
			return nil, mapPgError(err)
		}
		event.EventType = domain.JobEventType(eventTypeStr)
		if fromStateStr != nil {
			fs := domain.JobState(*fromStateStr)
			event.FromState = &fs
		}
		if toStateStr != nil {
			ts := domain.JobState(*toStateStr)
			event.ToState = &ts
		}
		if len(detailsRaw) > 0 {
			var details map[string]any
			if err := json.Unmarshal(detailsRaw, &details); err == nil {
				event.Details = details
			}
		}
		events = append(events, &event)
	}
	if err := rows.Err(); err != nil {
		return nil, mapPgError(err)
	}
	return events, nil
}

// mapPgError maps PostgreSQL SQLSTATE and constraint codes to typed domain errors.
func mapPgError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrJobNotFound
	}

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505": // unique_violation
			if strings.Contains(pgErr.ConstraintName, "results_pkey") {
				return domain.ErrJobAlreadyTerminal
			}
			if strings.Contains(pgErr.ConstraintName, "idx_attempts_active_per_job") {
				return domain.ErrInvalidRequest
			}
			if strings.Contains(pgErr.ConstraintName, "jobs_pkey") {
				return domain.ErrInvalidRequest
			}
			return domain.ErrInvalidRequest
		case "23503": // foreign_key_violation
			// workers.node_id names a node that is not registered (ADR-0022 Section 4.3). Exactly this
			// constraint only; every other foreign key keeps its mapping below.
			if pgErr.ConstraintName == fkWorkersNode {
				return domain.ErrNodeNotFound
			}
			if strings.Contains(pgErr.ConstraintName, "attempts_job_id_fkey") {
				return domain.ErrJobNotFound
			}
			if strings.Contains(pgErr.ConstraintName, "attempts_worker_id_fkey") {
				return domain.ErrWorkerNotFound
			}
			return domain.ErrInvalidRequest
		case "23514": // check_violation
			if strings.Contains(pgErr.ConstraintName, "chk_jobs_payload_size") {
				return domain.ErrPayloadTooLarge
			}
			if strings.Contains(pgErr.ConstraintName, "chk_attempts_output_size") {
				return domain.ErrOutputTooLarge
			}
			if strings.Contains(pgErr.ConstraintName, "chk_jobs_max_attempts") {
				return fmt.Errorf("%w: max_attempts must be between 1 and 20", domain.ErrInvalidRequest)
			}
			if strings.Contains(pgErr.ConstraintName, "chk_jobs_timeout") {
				return fmt.Errorf("%w: timeout_seconds must be between 1 and 86400", domain.ErrInvalidRequest)
			}
			if strings.Contains(pgErr.ConstraintName, "chk_workers_total_slots_range") || strings.Contains(pgErr.ConstraintName, "chk_workers_slots") {
				return fmt.Errorf("%w: total_slots must be between 1 and 1024", domain.ErrInvalidRequest)
			}
			if strings.Contains(pgErr.ConstraintName, "chk_workers_version_length") {
				return fmt.Errorf("%w: version length must not exceed 64 characters", domain.ErrInvalidRequest)
			}
			if strings.Contains(pgErr.ConstraintName, "chk_workers_supported_tasks_count") {
				return fmt.Errorf("%w: supported_tasks must contain at most 16 tasks", domain.ErrInvalidRequest)
			}
			return domain.ErrInvalidRequest
		case "22001": // string_data_right_truncation
			return fmt.Errorf("%w: field length exceeds maximum allowed characters", domain.ErrInvalidRequest)
		case "22003": // numeric_value_out_of_range
			return fmt.Errorf("%w: numeric value out of range", domain.ErrInvalidRequest)
		}
	}
	return err
}

// claimDemand is the demand snapshot the claim wrote to the attempt row (V2-3d2a: the claim returns the
// snapshot so the poll reply needs no second read).
func claimDemand(req *domain.Requirements) *int64 {
	if req == nil {
		return nil
	}
	return req.MemoryMB
}
