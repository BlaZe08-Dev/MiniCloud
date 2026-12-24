package coordinator

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/executor"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

var idCounter int64

// Open-job limit defaults and errors (ADR-0025 Section 8, V3-2e).
const (
	DefaultClientMaxOpenJobs = storage.DefaultClientMaxOpenJobs
	DefaultGlobalMaxOpenJobs = storage.DefaultGlobalMaxOpenJobs
)

var (
	// ErrQueueLimit is returned when an authenticated client reaches its non-terminal job limit
	// (429 QUEUE_LIMIT with Retry-After: 1).
	ErrQueueLimit = storage.ErrQueueLimit
	// ErrQueueFull is returned when the cluster reaches the global non-terminal job limit
	// (503 QUEUE_FULL with Retry-After: 1).
	ErrQueueFull = storage.ErrQueueFull
)

// generateID creates a unique, readable identifier with the given prefix.
func generateID(prefix string) string {
	seq := atomic.AddInt64(&idCounter, 1)
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("%s_%d_%s", prefix, seq, hex.EncodeToString(b))
}

// Clock provides time abstraction for deterministic testing.
type Clock interface {
	Now() time.Time
}

type realClock struct{}

func (realClock) Now() time.Time {
	return time.Now().UTC()
}

// WorkAssignment represents the payload delivered to a worker upon claiming a job attempt.
type WorkAssignment struct {
	JobID          string          `json:"job_id"`
	AttemptID      string          `json:"attempt_id"`
	AttemptNo      int             `json:"attempt_no"`
	LeaseToken     string          `json:"lease_token"`
	TaskType       string          `json:"task_type"`
	Payload        json.RawMessage `json:"payload"`
	TimeoutSeconds int             `json:"timeout_seconds"`
	// LeaseExpiresAt and LeaseDurationSeconds are the additive lease metadata of protocol 6.2:
	// the worker derives its renewal interval (one third of the lease) from the duration.
	LeaseExpiresAt       *time.Time `json:"lease_expires_at,omitempty"`
	LeaseDurationSeconds int        `json:"lease_duration_seconds,omitempty"`
	// Policy names the policy that made the claim (ADR-0017 D13, Section 5.1). FallbackReason is
	// set only on a round_robin_fallback claim: lapses or age.
	Policy         string `json:"policy,omitempty"`
	FallbackReason string `json:"fallback_reason,omitempty"`
	// Requirements and ResourceCheck are present only for a job with memory_mb (ADR-0023 Sections
	// 7.5 and 10): a job with only os or arch is not checked by the worker.
	Requirements  *domain.Requirements `json:"requirements,omitempty"`
	ResourceCheck *ResourceCheck       `json:"resource_check,omitempty"`
}

// ResourceCheck is what the worker needs for its final memory check: the reserve the coordinator
// admitted the job with and the node's assigned telemetry interval (ADR-0023 Section 7.5).
type ResourceCheck struct {
	MemoryReserveMB     int64 `json:"memory_reserve_mb"`
	TelemetryIntervalMS int64 `json:"telemetry_interval_ms"`
}

// Service orchestrates jobs, worker coordination, scheduling, and attempt lifecycle.
type Service struct {
	mu            sync.Mutex
	repo          storage.Repository
	scheduler     scheduler.Scheduler
	executorReg   *executor.Registry
	clock         Clock
	workerTimeout time.Duration
	leaseDuration time.Duration
	// auditRetention is MINICLOUD_AUDIT_RETENTION (ADR-0025 Section 9.2); 0 keeps audit events
	// forever. Set before the sweeper starts (SetAuditRetention); read only by the sweeper goroutine.
	auditRetention time.Duration

	// defaultMaxAttempts applies to a job submitted without max_attempts
	// (MINICLOUD_DEFAULT_MAX_ATTEMPTS). Written under s.mu then settingsMu, read under settingsMu.
	defaultMaxAttempts int

	// Dispatch policy and round-robin settings (assignment.go). The zero policy is fifo_pull;
	// NewService sets assignment to DefaultAssignmentSettings (F-5a-1).
	policy     string
	assignment AssignmentSettings

	// Poll-time refresh state (ADR-0017 Section 3.2, N6). Read and written under s.mu only.
	refreshInFlight      bool
	refreshLastAttemptAt time.Time
	refreshLastFailed    bool

	// Lease sweeper settings (sweeper.go).
	startupGrace time.Duration
	outageWindow time.Duration
	sweepRand    func() float64

	// Grace state the lease sweeper hands to the assignment pass (ADR-0017 Section 4.4,
	// assignment_loop.go). Guarded by graceMu, not s.mu: the sweeper never takes s.mu.
	graceMu     sync.Mutex
	graceSource bool                   // a LeaseSweeper exists for this service
	graceReady  bool                   // its last tick succeeded, so passGrace is current
	passGrace   domain.SweepGraceState // the grace state of its last successful tick
	// pendingCap is how long the pending state may last (implementation note 25); pendingSince is
	// its start on the repository clock, zero until a pass or poll has read it.
	pendingCap   time.Duration
	pendingSince time.Time

	// assignKick wakes the assignment loop (kickAssignment): a submit, or a freed worker slot
	// (RR-WAKE). Sends never block, and the buffer of one coalesces a burst into one extra pass
	// (ADR-0017 Section 2.1).
	assignKick chan struct{}

	// Node settings (nodes.go). Set by SetNodeSettings; read without s.mu (set at startup).
	nodeHardwareLimit     domain.HardwareChangePolicy
	nodeMaxCount          int
	nodeTelemetryInterval time.Duration

	// Placement settings (placement.go, ADR-0023 V2-3c). Written under s.mu then settingsMu; read under
	// s.mu (poll, pass, sweeper) or under settingsMu alone (request paths that never took s.mu: the job
	// view, submit, decline).
	settingsMu         sync.RWMutex
	placementMemory    domain.MemoryHeadroom
	placementCooldown  time.Duration
	unplaceableTimeout time.Duration
	maxDeclines        int
	clientMaxOpenJobs  int
	globalMaxOpenJobs  int

	// metrics are the series of ADR-0028 Section 5.2 (metrics.go); no-ops until SetMetrics.
	metrics serviceMetrics
}

// NewService constructs a new Coordinator Service. Dispatch flows through repo.DispatchNextJob
// (ADR-0011 Option A, policy fifo_pull) for every repository implementation, so the in-memory
// and PostgreSQL modes share the same dispatch, retry and cancellation behavior and no
// in-process queue can grow without bound (SEC-010).
func NewService(repo storage.Repository, sched scheduler.Scheduler, reg *executor.Registry, workerTimeout time.Duration) *Service {
	if workerTimeout <= 0 {
		workerTimeout = 10 * time.Second
	}
	s := &Service{
		repo:                  repo,
		scheduler:             sched,
		executorReg:           reg,
		clock:                 realClock{},
		workerTimeout:         workerTimeout,
		leaseDuration:         domain.DefaultLeaseDuration,
		defaultMaxAttempts:    DefaultMaxAttempts,
		assignment:            DefaultAssignmentSettings(),
		startupGrace:          DefaultStartupGracePeriod,
		outageWindow:          DefaultOutageGraceWindow,
		sweepRand:             newSweepRand(),
		assignKick:            make(chan struct{}, 1),
		nodeHardwareLimit:     domain.HardwareChangePolicy{MaxChanges: domain.DefaultHardwareMaxChanges, Window: domain.DefaultHardwareChangeWindow},
		nodeMaxCount:          DefaultNodeMaxCount,
		nodeTelemetryInterval: domain.DefaultTelemetryInterval,
		placementCooldown:     domain.DefaultDeclineCooldown,
		unplaceableTimeout:    domain.DefaultUnplaceableTimeout,
		maxDeclines:           domain.DefaultMaxDeclines,
		clientMaxOpenJobs:     DefaultClientMaxOpenJobs,
		globalMaxOpenJobs:     DefaultGlobalMaxOpenJobs,
	}
	s.pushPlacementLocked()
	if lc, ok := repo.(storage.OpenJobLimitConfigurable); ok {
		lc.SetOpenJobLimits(s.clientMaxOpenJobs, s.globalMaxOpenJobs)
	}
	return s
}

// NewPostgresService constructs a Coordinator Service for the PostgreSQL repository.
// It is equivalent to NewService and is kept so existing wiring does not change.
func NewPostgresService(repo storage.Repository, sched scheduler.Scheduler, reg *executor.Registry, workerTimeout time.Duration) *Service {
	return NewService(repo, sched, reg, workerTimeout)
}

// Ping checks repository reachability for readiness probes.
func (s *Service) Ping(ctx context.Context) error {
	return s.repo.Ping(ctx)
}

// SetClock injects a custom clock (e.g. for deterministic unit tests).
func (s *Service) SetClock(c Clock) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = c
}

// SetLeaseDuration sets the lease length advertised to workers in poll responses. It must equal
// the lease duration the repository stamps (both come from MINICLOUD_LEASE_DURATION in the
// coordinator binary); the repository remains the authority for expiry.
func (s *Service) SetLeaseDuration(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d > 0 {
		s.leaseDuration = d
	}
}

// SetDefaultMaxAttempts sets the max_attempts given to a job submitted without one
// (MINICLOUD_DEFAULT_MAX_ATTEMPTS). A value outside MinMaxAttempts..MaxMaxAttempts is refused and
// the current default stays.
func (s *Service) SetDefaultMaxAttempts(n int) error {
	if n < MinMaxAttempts || n > MaxMaxAttempts {
		return fmt.Errorf("%w: default max_attempts must be between %d and %d (got %d)", domain.ErrInvalidRequest, MinMaxAttempts, MaxMaxAttempts, n)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	s.defaultMaxAttempts = n
	return nil
}

// DefaultMaxAttempts returns the max_attempts applied to a job submitted without one. POST /v1/jobs
// calls it on every request, so it reads under settingsMu alone and never waits behind a poll on s.mu.
func (s *Service) DefaultMaxAttempts() int {
	s.settingsMu.RLock()
	defer s.settingsMu.RUnlock()
	return s.defaultMaxAttempts
}

const (
	// BackgroundCallTimeout bounds one iteration of a background loop (lease sweeper tick, worker
	// reap) against the repository, so a half-open database connection cannot stall the loop
	// forever (F-4e-5). It matches the API request deadline.
	BackgroundCallTimeout = 8 * time.Second

	DefaultMaxAttempts    = 3
	MinMaxAttempts        = 1
	MaxMaxAttempts        = 20
	DefaultTimeoutSeconds = 60
	MinTimeoutSeconds     = 1
	MaxTimeoutSeconds     = 86400

	MinWorkerSlots          = 1
	MaxWorkerSlots          = 1024
	MaxWorkerVersionLength  = 64
	MaxWorkerSupportedTasks = 16
	MaxTaskNameLength       = 64
)

func isValidTaskName(name string) bool {
	if len(name) == 0 || len(name) > MaxTaskNameLength {
		return false
	}
	for i := 0; i < len(name); i++ {
		b := name[i]
		if (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_' {
			continue
		}
		return false
	}
	return true
}

// SetOpenJobLimits configures the per-client and global non-terminal job caps (ADR-0025 Section 8).
// Both values must be positive.
func (s *Service) SetOpenJobLimits(clientMax, globalMax int) error {
	if clientMax <= 0 {
		return fmt.Errorf("client max open jobs must be positive, got %d", clientMax)
	}
	if globalMax <= 0 {
		return fmt.Errorf("global max open jobs must be positive, got %d", globalMax)
	}
	s.settingsMu.Lock()
	s.clientMaxOpenJobs = clientMax
	s.globalMaxOpenJobs = globalMax
	s.settingsMu.Unlock()
	if lc, ok := s.repo.(storage.OpenJobLimitConfigurable); ok {
		lc.SetOpenJobLimits(clientMax, globalMax)
	}
	return nil
}

// SubmitJob validates a new job submission, records it in SUBMITTED, and transitions to QUEUED.
func (s *Service) SubmitJob(ctx context.Context, taskType string, payload []byte, timeoutSec, maxAttempts int) (*domain.Job, error) {
	return s.SubmitJobWithRequirements(ctx, taskType, payload, timeoutSec, maxAttempts, nil)
}

// SubmitJobWithRequirements is SubmitJob with the optional requirements of ADR-0023 Section 4.1. A nil
// or empty req is no requirement. memory_mb while the memory settings are not configured is refused
// and nothing is written (Section 4.1 "Demand needs configuration"); os and arch need no setting.
func (s *Service) SubmitJobWithRequirements(ctx context.Context, taskType string, payload []byte, timeoutSec, maxAttempts int, req *domain.Requirements) (*domain.Job, error) {
	return s.SubmitJobAs(ctx, nil, taskType, payload, timeoutSec, maxAttempts, req)
}

// SubmitJobAs is SubmitJobWithRequirements recording owner as the job's owning API client
// (ADR-0025 Section 7.2); nil means no owner (MINICLOUD_AUTH_MODE=off).
func (s *Service) SubmitJobAs(ctx context.Context, owner *string, taskType string, payload []byte, timeoutSec, maxAttempts int, req *domain.Requirements) (*domain.Job, error) {
	if len(payload) > executor.MaxPayloadSizeBytes {
		return nil, domain.ErrPayloadTooLarge
	}

	// A task name outside the allowlist character set and length is rejected without being echoed
	// back in the error message (F-4e-11).
	if !isValidTaskName(taskType) {
		return nil, domain.ErrUnknownTaskType
	}
	task, err := s.executorReg.Get(taskType)
	if err != nil {
		return nil, err
	}

	if err := task.Validate(payload); err != nil {
		return nil, fmt.Errorf("%w: %v", domain.ErrInvalidRequest, err)
	}

	if maxAttempts < MinMaxAttempts || maxAttempts > MaxMaxAttempts {
		return nil, fmt.Errorf("%w: max_attempts must be between %d and %d (got %d)", domain.ErrInvalidRequest, MinMaxAttempts, MaxMaxAttempts, maxAttempts)
	}
	if timeoutSec < MinTimeoutSeconds || timeoutSec > MaxTimeoutSeconds {
		return nil, fmt.Errorf("%w: timeout_seconds must be between %d and %d (got %d)", domain.ErrInvalidRequest, MinTimeoutSeconds, MaxTimeoutSeconds, timeoutSec)
	}

	if req != nil {
		if err := req.Validate(); err != nil {
			return nil, err
		}
		if req.MemoryMB != nil {
			s.settingsMu.RLock()
			configured := s.placementMemory.Configured
			s.settingsMu.RUnlock()
			if !configured {
				return nil, fmt.Errorf("%w: requirements.memory_mb needs the coordinator memory settings (MINICLOUD_RESOURCE_MEMORY_*), which are not configured", domain.ErrInvalidRequest)
			}
		}
	}
	if v, ok := task.(requirementsValidator); ok {
		if err := v.ValidateRequirements(payload, req); err != nil {
			return nil, err
		}
	}

	now := s.clock.Now()
	job := &domain.Job{
		ID:             generateID("job"),
		TaskType:       taskType,
		Payload:        payload,
		State:          domain.StateSubmitted,
		MaxAttempts:    maxAttempts,
		TimeoutSeconds: timeoutSec,
		CreatedAt:      now,
		UpdatedAt:      now,
		Requirements:   req,
		OwnerClientID:  owner,
	}

	// Validate and apply transition SUBMITTED -> QUEUED
	if err := job.TransitionTo(domain.StateQueued); err != nil {
		return nil, err
	}

	if err := s.repo.SubmitJob(ctx, job); err != nil {
		return nil, err
	}

	s.kickAssignment() // submit trigger (ADR-0017 Section 2.1)
	s.metrics.submissions.Inc(job.TaskType)

	slog.Info("job submitted and queued",
		"job_id", job.ID,
		"task_type", job.TaskType,
		"state", job.State,
		"max_attempts", job.MaxAttempts,
	)

	return job, nil
}

// GetJob retrieves a job and its latest status.
func (s *Service) GetJob(ctx context.Context, id string) (*domain.Job, error) {
	return s.repo.GetJob(ctx, id)
}

// ListJobs returns one page of job summaries, newest first.
func (s *Service) ListJobs(ctx context.Context, q storage.JobListQuery) ([]*storage.JobSummary, error) {
	return s.repo.ListJobs(ctx, q)
}

// ListAttempts retrieves all attempt history for a job.
func (s *Service) ListAttempts(ctx context.Context, jobID string) ([]*domain.Attempt, error) {
	// Verify job exists
	if _, err := s.repo.GetJob(ctx, jobID); err != nil {
		return nil, err
	}
	return s.repo.ListAttemptsByJob(ctx, jobID)
}

// CancelJob cancels a queued or running job atomically.
func (s *Service) CancelJob(ctx context.Context, id string) (*domain.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	job, err := s.repo.CancelJob(ctx, id)
	if err != nil {
		return nil, err
	}

	// A QUEUED or RETRYING job cancelled at once drops its reservation, a slot for the pass. A RUNNING
	// job only becomes CANCEL_REQUESTED: its slot frees on the worker's commit or the sweep.
	if job.State == domain.StateCancelled {
		s.kickAssignment()
	}

	slog.Info("job cancellation requested",
		"job_id", job.ID,
		"state", job.State,
	)

	return job, nil
}

// RegisterWorker registers or updates a worker process.
// Validation bounds (SEC-015, SEC-016, SEC-017):
//   - TotalSlots must be between 1 and 1024.
//   - Version length must not exceed 64 characters; empty version is allowed (default: "").
//   - SupportedTasks must contain at most 16 unique tasks; each task name must be 1..64 chars of [a-z0-9_].
//     Duplicates are removed automatically.
//     An empty SupportedTasks list is allowed (the worker registers but cannot claim any jobs).
//     Unknown task names are accepted upon registration to support rolling worker upgrades.
func (s *Service) RegisterWorker(ctx context.Context, worker *domain.Worker) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if worker.ID == "" {
		return fmt.Errorf("%w: worker_id cannot be empty", domain.ErrInvalidRequest)
	}
	if worker.TotalSlots < MinWorkerSlots || worker.TotalSlots > MaxWorkerSlots {
		return fmt.Errorf("%w: total_slots must be between %d and %d", domain.ErrInvalidRequest, MinWorkerSlots, MaxWorkerSlots)
	}
	if len(worker.Version) > MaxWorkerVersionLength {
		return fmt.Errorf("%w: version length cannot exceed %d characters", domain.ErrInvalidRequest, MaxWorkerVersionLength)
	}
	if len(worker.SupportedTasks) > 1000 {
		return fmt.Errorf("%w: supported_tasks list is too large", domain.ErrInvalidRequest)
	}
	seenTasks := make(map[string]struct{}, len(worker.SupportedTasks))
	dedupedTasks := make([]string, 0, len(worker.SupportedTasks))
	for _, task := range worker.SupportedTasks {
		if !isValidTaskName(task) {
			return fmt.Errorf("%w: invalid task name %q in supported_tasks", domain.ErrInvalidRequest, task)
		}
		if _, seen := seenTasks[task]; !seen {
			seenTasks[task] = struct{}{}
			dedupedTasks = append(dedupedTasks, task)
		}
	}
	if len(dedupedTasks) > MaxWorkerSupportedTasks {
		return fmt.Errorf("%w: supported_tasks cannot exceed %d tasks", domain.ErrInvalidRequest, MaxWorkerSupportedTasks)
	}
	worker.SupportedTasks = dedupedTasks
	worker.Status = domain.WorkerStatusHealthy

	now := s.clock.Now()
	worker.LastHeartbeatAt = now
	worker.RegisteredAt = now

	if err := s.repo.UpsertWorker(ctx, worker); err != nil {
		return err
	}

	slog.Info("worker registered",
		"worker_id", worker.ID,
		"version", worker.Version,
		"slots", worker.TotalSlots,
		"supported_tasks", worker.SupportedTasks,
	)

	return nil
}

// Heartbeat records a worker heartbeat and updates its available capacity.
// A valid heartbeat from an UNHEALTHY worker restores its status to HEALTHY.
func (s *Service) Heartbeat(ctx context.Context, workerID string, availableSlots int) error {
	_, err := s.HeartbeatDraining(ctx, workerID, availableSlots)
	return err
}

// HeartbeatDraining is Heartbeat that also reports whether the worker is DRAINING (a heartbeat keeps a
// drain, ADR-0026 Section 7.2).
func (s *Service) HeartbeatDraining(ctx context.Context, workerID string, availableSlots int) (bool, error) {
	return s.repo.RecordHeartbeat(ctx, workerID, availableSlots)
}

// ListWorkers returns all registered workers.
func (s *Service) ListWorkers(ctx context.Context) ([]*domain.Worker, error) {
	return s.repo.ListWorkers(ctx)
}

// ReapInactiveWorkers scans registered workers and marks any worker UNHEALTHY
// whose last heartbeat is older than workerTimeout.
func (s *Service) ReapInactiveWorkers(ctx context.Context) ([]string, error) {
	reaped, err := s.repo.ReapStaleWorkers(ctx, s.workerTimeout)
	if err != nil {
		return nil, err
	}
	if len(reaped) > 0 {
		slog.Warn("reaped inactive workers due to heartbeat timeout",
			"count", len(reaped),
			"worker_ids", reaped,
			"timeout", s.workerTimeout,
		)
	}
	return reaped, nil
}

// StartReaper runs a periodic reaper loop until the context is cancelled.
func (s *Service) StartReaper(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			reapCtx, cancel := context.WithTimeout(ctx, BackgroundCallTimeout)
			_, _ = s.ReapInactiveWorkers(reapCtx)
			cancel()
		}
	}
}

// PollWork allows an idle worker with capacity to claim an eligible queued job.
// A poll from an UNHEALTHY worker does not count as liveness and returns ErrWorkerUnhealthy.
//
// A DRAINING worker is refused by the same status checks; its poll answers ErrNoQueuedJobs (204) instead
// of ErrWorkerUnhealthy (ADR-0026 Section 5.2).
func (s *Service) PollWork(ctx context.Context, workerID string) (*WorkAssignment, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, err := s.pollLocked(ctx, workerID)
	if errors.Is(err, domain.ErrWorkerUnhealthy) {
		if w, gerr := s.repo.GetWorker(ctx, workerID); gerr == nil && w.Status == domain.WorkerStatusDraining {
			return nil, domain.ErrNoQueuedJobs
		}
	}
	return a, err
}

func (s *Service) pollLocked(ctx context.Context, workerID string) (*WorkAssignment, error) {
	if s.policy == domain.DispatchPolicyRoundRobin {
		return s.pollRoundRobinLocked(ctx, workerID)
	}

	job, attempt, err := s.repo.DispatchNextJob(ctx, workerID)
	if err != nil {
		if errors.Is(err, domain.ErrWorkerNoCapacity) {
			return nil, domain.ErrNoWorkersAvailable
		}
		return nil, err
	}

	// Dispatch logging per ADR-0011 (fifo_pull): do NOT call scheduler.SelectWorker anywhere in the
	// dispatch path and do NOT emit "scheduler decision" logs from dispatch. internal/scheduler stays
	// unused in production code on purpose.
	slog.Info("job dispatched to worker",
		"job_id", attempt.JobID,
		"attempt_id", attempt.ID,
		"attempt_no", attempt.AttemptNo,
		"worker_id", workerID,
		"policy", "fifo_pull",
		"reason", "claimed by polling worker with capacity",
	)

	return s.assignmentLocked(ctx, job, attempt, domain.DispatchPolicyFifoPull, "")
}

// CommitResult commits an execution outcome reported by a worker atomically.
//
// CRITICAL INVARIANTS:
// 1. Rejects commit if job is already terminal.
// 2. Rejects stale attempts if attempt_id or lease_token does not match active attempt.
// 3. Rejects commit if reporting worker is not the worker assigned to the attempt (WORKER_MISMATCH).
// 4. Accepts commit from a worker marked UNHEALTHY if attempt_id, lease_token, and worker_id match.
func (s *Service) CommitResult(ctx context.Context, jobID, attemptID, leaseToken, workerID string, exitCode int, output, errSummary, errorClass string) (*domain.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	outcome := domain.AttemptOutcome{
		ExitCode: exitCode,
		Output:   output,
		Error:    errSummary,
	}
	// The class is worker input and is never trusted: only PERMANENT, TRANSIENT and UNKNOWN on a
	// failure are accepted, an omitted class is UNKNOWN, and LEASE_EXPIRED (the sweeper's alone) is
	// refused before anything is read or written.
	class, err := domain.NormalizeWorkerErrorClass(domain.ErrorClass(errorClass), domain.IsFailedOutcome(outcome))
	if err != nil {
		slog.Warn("result rejected: invalid error classification", "job_id", jobID, "attempt_id", attemptID)
		return nil, err
	}
	outcome.ErrorClassification = class

	job, err := s.repo.CommitAttempt(ctx, jobID, attemptID, leaseToken, workerID, outcome, s.retryBackoffLocked())
	if err != nil {
		if errors.Is(err, domain.ErrJobAlreadyTerminal) {
			slog.Warn("rejecting result for already-terminal job",
				"job_id", jobID,
				"attempt_id", attemptID,
			)
			return nil, domain.ErrJobAlreadyTerminal
		}
		if errors.Is(err, domain.ErrStaleAttempt) {
			slog.Warn("stale attempt rejected",
				"job_id", jobID,
				"attempt_id", attemptID,
			)
			return nil, domain.ErrStaleAttempt
		}
		if errors.Is(err, domain.ErrWorkerMismatch) {
			assignedWorker := "unknown"
			var mismatchErr *domain.WorkerMismatchError
			if errors.As(err, &mismatchErr) {
				assignedWorker = mismatchErr.AssignedWorker
			} else if att, getErr := s.repo.GetAttempt(ctx, attemptID); getErr == nil && att != nil {
				assignedWorker = att.WorkerID
			}
			slog.Warn("worker mismatch rejected: reporting worker not assigned to attempt",
				"job_id", jobID,
				"attempt_id", attemptID,
				"assigned_worker", assignedWorker,
				"reporting_worker", workerID,
			)
			return nil, domain.ErrWorkerMismatch
		}
		return nil, err
	}

	s.kickAssignment()                  // the attempt's slot is free (RR-WAKE)
	finished := domain.AttemptCompleted // the end state CommitAttempt gives the attempt
	if domain.IsFailedOutcome(outcome) {
		finished = domain.AttemptFailed
	}
	s.metrics.attemptsFinished.Inc(string(finished))

	slog.Info("job result committed",
		"job_id", job.ID,
		"attempt_id", attemptID,
		"final_state", job.State,
		"exit_code", exitCode,
		"error_class", string(class),
	)

	return job, nil
}

// RenewLease extends the lease of the caller's attempt, or reports that the job was cancelled
// (ADR-0014, ADR-0016: the renewal response is the sole cancellation channel). All decisions,
// including the 409 evaluation order, are made by repo.RenewLease under the row locks; the service
// only logs rejections. It takes no service-wide lock, so a slow commit never delays a renewal,
// and it writes no event: a rejected renewal changes nothing (owner decision Q-8).
func (s *Service) RenewLease(ctx context.Context, jobID, attemptID, leaseToken, workerID string) (*domain.LeaseRenewal, error) {
	renewal, err := s.repo.RenewLease(ctx, jobID, attemptID, leaseToken, workerID)
	if err != nil {
		switch {
		case errors.Is(err, domain.ErrJobAlreadyTerminal),
			errors.Is(err, domain.ErrLeaseExpired),
			errors.Is(err, domain.ErrStaleAttempt),
			errors.Is(err, domain.ErrWorkerMismatch):
			slog.Warn("lease renewal rejected",
				"job_id", jobID,
				"attempt_id", attemptID,
				"reporting_worker", workerID,
				"reason", err.Error(),
			)
		}
		return nil, err
	}
	return renewal, nil
}
