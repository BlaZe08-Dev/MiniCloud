package postgres

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// DeclineAttempt is the decline transaction of ADR-0023 Sections 7.1 to 7.3. Lock order: jobs ->
// attempts -> job_events, the order CommitAttempt uses; no workers or nodes lock. The checks and
// their order are CommitAttempt's. Demand is released by the state change itself: reserved(n) and
// worker_capacity sum only PENDING and RUNNING attempts.
func (r *Repository) DeclineAttempt(ctx context.Context, jobID, attemptID, leaseToken, workerID string, reason domain.DeclineReason, p storage.DeclineParams) (*domain.Job, error) {
	defer r.observe("DeclineAttempt", time.Now())
	if p.MaxDeclines < 1 {
		return nil, domain.ErrInvalidRequest
	}
	// ADR-0025 Section 6.6: attempt, token and worker are checked before the job row is locked.
	if err := r.checkAttemptCredentials(ctx, jobID, attemptID, leaseToken, workerID); err != nil {
		return nil, err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer tx.Rollback(ctx)

	var (
		job              domain.Job
		jobStateStr      string
		currentAttemptID *string
		memoryMB         *int64
		reqOS, reqArch   *string
	)
	err = tx.QueryRow(ctx, `
		SELECT id, task_type, payload, state, max_attempts, timeout_seconds, current_attempt_id, created_at, updated_at, req_memory_mb::bigint, req_os, req_arch
		FROM jobs WHERE id = $1 FOR UPDATE;`, jobID).Scan(
		&job.ID, &job.TaskType, &job.Payload, &jobStateStr, &job.MaxAttempts, &job.TimeoutSeconds, &currentAttemptID, &job.CreatedAt, &job.UpdatedAt, &memoryMB, &reqOS, &reqArch)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrJobNotFound
		}
		return nil, mapPgError(err)
	}
	job.State = domain.JobState(jobStateStr)
	if job.State.IsTerminal() {
		// As CommitAttempt, but only for a still-RUNNING current attempt: it is closed and the
		// late-result event written. Any other attempt (a replayed decline) writes nothing.
		var st string
		err := tx.QueryRow(ctx, `SELECT state FROM attempts WHERE id = $1 AND job_id = $2 FOR UPDATE;`, attemptID, jobID).Scan(&st)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, mapPgError(err)
		}
		if err == nil && st == string(domain.AttemptRunning) && currentAttemptID != nil && *currentAttemptID == attemptID {
			if err := rejectTerminalCommit(ctx, tx, &job, currentAttemptID, attemptID, workerID); err != nil {
				return nil, err
			}
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, mapPgError(err)
		}
		return nil, domain.ErrJobAlreadyTerminal
	}

	var namedState string
	err = tx.QueryRow(ctx, `SELECT state FROM attempts WHERE id = $1 AND job_id = $2 FOR UPDATE;`, attemptID, jobID).Scan(&namedState)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, mapPgError(err)
	}
	if err == nil && namedState == string(domain.AttemptLost) {
		return nil, domain.ErrLeaseExpired // writes nothing (unlike /result, which records a late result)
	}
	if currentAttemptID == nil || *currentAttemptID != attemptID {
		return nil, domain.ErrStaleAttempt
	}
	job.CurrentAttemptID = *currentAttemptID

	var (
		att            domain.Attempt
		leaseTokenHash string
		attStateStr    string
	)
	err = tx.QueryRow(ctx, `
		SELECT id, job_id, attempt_no, worker_id, lease_token_hash, state, node_id
		FROM attempts WHERE id = $1 FOR UPDATE;`, attemptID).Scan(
		&att.ID, &att.JobID, &att.AttemptNo, &att.WorkerID, &leaseTokenHash, &attStateStr, &att.NodeID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrAttemptNotFound
		}
		return nil, mapPgError(err)
	}
	if attStateStr != string(domain.AttemptRunning) {
		return nil, domain.ErrStaleAttempt
	}
	if subtle.ConstantTimeCompare([]byte(leaseTokenHash), []byte(domain.HashLeaseToken(leaseToken))) != 1 {
		return nil, domain.ErrStaleAttempt
	}
	if att.WorkerID != workerID {
		return nil, &domain.WorkerMismatchError{AssignedWorker: att.WorkerID, ReportingWorker: workerID}
	}

	// The whole requirements object, so the job view of the reply (V2-3d2a) echoes it as GET does.
	var req *domain.Requirements
	if memoryMB != nil || reqOS != nil || reqArch != nil {
		req = &domain.Requirements{MemoryMB: memoryMB, OS: reqOS, Arch: reqArch}
	}
	job.Requirements = req
	if err := domain.ValidateDecline(reason, job.TaskType, req, att.NodeID); err != nil {
		return nil, err
	}

	previous, err := declinedCountTx(ctx, tx, jobID)
	if err != nil {
		return nil, err
	}
	declines := previous + 1
	outcome := domain.ResolveDecline(job.State, declines, p.MaxDeclines)
	target := outcome.JobState()
	if err := domain.ValidateJobTransition(job.State, target); err != nil {
		return nil, err
	}

	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp();`).Scan(&now); err != nil {
		return nil, mapPgError(err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE attempts SET state = 'DECLINED', decline_reason = $1, finished_at = $2, error = $3,
		       error_class = NULL, exit_code = NULL, output = NULL
		WHERE id = $4;`, string(reason), now, "declined: "+string(reason), attemptID); err != nil {
		return nil, mapPgError(err)
	}
	var updatedAt time.Time
	if err := tx.QueryRow(ctx, `UPDATE jobs SET state = $1, not_before = NULL, updated_at = $2 WHERE id = $3 RETURNING updated_at;`,
		string(target), now, jobID).Scan(&updatedAt); err != nil {
		return nil, mapPgError(err)
	}
	if outcome == domain.DeclineRequeue {
		// A decline requeue is a waiting_since site (V2-3c decision D4); the job has demand, so it has requirements.
		if err := markWaitingTx(ctx, tx, jobID); err != nil {
			return nil, err
		}
	}

	insert := func(typ domain.JobEventType, details map[string]any) error {
		raw, err := json.Marshal(details)
		if err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO job_events (job_id, attempt_id, event_type, from_state, to_state, details, created_at)
			VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7);`,
			jobID, attemptID, string(typ), string(job.State), string(target), string(raw), now)
		return mapPgError(err)
	}
	if err := insert(domain.JobEventDeclined, domain.DeclinedDetails(&att, reason, declines, now, p.Cooldown, job.State, target)); err != nil {
		return nil, err
	}
	switch outcome {
	case domain.DeclineCap:
		err = insert(domain.JobEventFailed, domain.DeclineCapFailedDetails(declines, reason))
	case domain.DeclineCancel:
		err = insert(domain.JobEventCancelled, domain.DeclineCancelledDetails())
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPgError(err)
	}
	job.State, job.UpdatedAt, job.NotBefore = target, updatedAt, nil
	return &job, nil
}

// declinedCountTx counts the DECLINED attempts of a job. The caller holds the job row lock, so the
// count cannot change underneath it (a decline needs that lock).
func declinedCountTx(ctx context.Context, tx pgx.Tx, jobID string) (int, error) {
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM attempts WHERE job_id = $1 AND state = 'DECLINED';`, jobID).Scan(&n); err != nil {
		return 0, mapPgError(err)
	}
	return n, nil
}
