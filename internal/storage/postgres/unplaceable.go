package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// The two sweeper steps of ADR-0023 slice V2-3c (Sections 6.1.3 to 6.1.5). Each reads up to p.Limit
// candidate IDs without locks, oldest first, then handles each job in its own transaction: lock_timeout,
// the job row FOR UPDATE SKIP LOCKED with the QUEUED/RETRYING re-check, holdable(j) evaluated in Go
// (holdableTx), and a write only when a value changes. Lock order jobs -> job_events; no workers or
// nodes lock (holdableTx reads without locks).

var _ storage.UnplaceableRepository = (*Repository)(nil)

// unplaceableRow is a locked job's placement state.
type unplaceableRow struct {
	taskType                string
	state                   domain.JobState
	req                     *domain.Requirements
	since, episode, waiting *time.Time
	reason, detail          *string
	now                     time.Time
}

type stepOutcome int

const (
	stepNone stepOutcome = iota
	stepSkipped
	stepMarked
	stepRefreshed
	stepEpisode
	stepMarkedAndEpisode
	stepRefreshedAndEpisode
	stepCleared
	stepFailed
)

func (o stepOutcome) add(res *storage.UnplaceableResult) {
	switch o {
	case stepSkipped:
		res.Skipped++
	case stepMarked:
		res.Marked++
	case stepRefreshed:
		res.Refreshed++
	case stepEpisode:
		res.Episodes++
	case stepMarkedAndEpisode:
		res.Marked++
		res.Episodes++
	case stepRefreshedAndEpisode:
		res.Refreshed++
		res.Episodes++
	case stepCleared:
		res.Cleared++
	case stepFailed:
		res.Failed++
	}
}

// MarkUnplaceable is sweeper step 1 (ADR-0023 Section 6.1.3).
func (r *Repository) MarkUnplaceable(ctx context.Context, p storage.UnplaceableParams) (storage.UnplaceableResult, error) {
	defer r.observe("MarkUnplaceable", time.Now())
	rows, err := r.pool.Query(ctx, `
		SELECT id FROM jobs
		WHERE state IN ('QUEUED', 'RETRYING')
		  AND (req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL)
		ORDER BY created_at ASC, id ASC
		LIMIT $1;`, p.Limit)
	if err != nil {
		return storage.UnplaceableResult{}, mapPgError(err)
	}
	return r.unplaceableStep(ctx, rows, p, markUnplaceableTx)
}

// FailUnplaceable is sweeper step 2 (ADR-0023 Sections 6.1.3 and 6.1.5). p.Timeout 0 fails nothing.
func (r *Repository) FailUnplaceable(ctx context.Context, p storage.UnplaceableParams) (storage.UnplaceableResult, error) {
	defer r.observe("FailUnplaceable", time.Now())
	if p.Timeout <= 0 {
		return storage.UnplaceableResult{}, nil
	}
	rows, err := r.pool.Query(ctx, `
		SELECT id FROM jobs
		WHERE state IN ('QUEUED', 'RETRYING')
		  AND (req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL)
		  AND ((unplaceable_episode_at IS NOT NULL AND unplaceable_since <= clock_timestamp() - make_interval(secs => $2::double precision))
		       OR waiting_since <= clock_timestamp() - make_interval(secs => $2::double precision))
		ORDER BY created_at ASC, id ASC
		LIMIT $1;`, p.Limit, p.Timeout.Seconds())
	if err != nil {
		return storage.UnplaceableResult{}, mapPgError(err)
	}
	return r.unplaceableStep(ctx, rows, p, failUnplaceableTx)
}

type stepFunc func(ctx context.Context, tx pgx.Tx, jobID string, row unplaceableRow, p storage.UnplaceableParams) (stepOutcome, error)

func (r *Repository) unplaceableStep(ctx context.Context, rows pgx.Rows, p storage.UnplaceableParams, step stepFunc) (storage.UnplaceableResult, error) {
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return storage.UnplaceableResult{}, mapPgError(err)
	}
	res := storage.UnplaceableResult{Candidates: len(ids)}
	for _, id := range ids {
		o, err := r.unplaceableJob(ctx, id, p, step)
		if err != nil {
			return res, err
		}
		o.add(&res)
	}
	return res, nil
}

func (r *Repository) unplaceableJob(ctx context.Context, jobID string, p storage.UnplaceableParams, step stepFunc) (stepOutcome, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return 0, mapPgError(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', $1, true);`, lockTimeoutSetting(r.sweepLockTimeout)); err != nil {
		return 0, mapPgError(err)
	}
	var row unplaceableRow
	var state string
	var place jobPlacementScan
	err = tx.QueryRow(ctx, `
		SELECT task_type, state, req_memory_mb::bigint, req_os, req_arch,
		       unplaceable_since, unplaceable_reason, unplaceable_detail, unplaceable_episode_at, waiting_since, clock_timestamp()
		FROM jobs WHERE id = $1 AND state IN ('QUEUED', 'RETRYING')
		FOR UPDATE SKIP LOCKED;`, jobID).
		Scan(&row.taskType, &state, &place.memoryMB, &place.os, &place.arch,
			&row.since, &row.reason, &row.detail, &row.episode, &row.waiting, &row.now)
	if errors.Is(err, pgx.ErrNoRows) {
		return stepSkipped, nil // locked elsewhere (a claim, pass or cancel wins) or no longer waiting
	}
	if err != nil {
		if isLockNotAvailable(err) {
			return stepSkipped, nil
		}
		return 0, mapPgError(err)
	}
	row.state = domain.JobState(state)
	var j domain.Job
	place.apply(&j)
	row.req = j.Requirements
	if row.req.IsEmpty() {
		return stepNone, nil
	}
	o, err := step(ctx, tx, jobID, row, p)
	if err != nil || o == stepNone || o == stepSkipped {
		return o, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, mapPgError(err)
	}
	return o, nil
}

func strEq(a *string, b string) bool { return a != nil && *a == b }

func markUnplaceableTx(ctx context.Context, tx pgx.Tx, jobID string, row unplaceableRow, p storage.UnplaceableParams) (stepOutcome, error) {
	h, err := holdableTx(ctx, tx, row.req, row.taskType, p.WorkerTimeout, p.Memory)
	if err != nil {
		return 0, err
	}
	if h.Holdable {
		if row.since == nil {
			return stepNone, nil
		}
		// Holdable again: the never-admitted period starts now (V2-3c, Proposed; see the report).
		_, err := tx.Exec(ctx, `
			UPDATE jobs SET unplaceable_since = NULL, unplaceable_reason = NULL, unplaceable_detail = NULL, unplaceable_episode_at = NULL,
			       waiting_since = clock_timestamp()
			WHERE id = $1;`, jobID)
		return stepCleared, mapPgError(err)
	}
	out := stepNone
	since := row.now
	switch {
	case row.since == nil:
		out = stepMarked
	case !strEq(row.reason, string(h.Reason)) || !strEq(row.detail, h.Detail):
		out, since = stepRefreshed, *row.since
	default:
		since = *row.since
	}
	episode := row.episode == nil && !since.After(row.now.Add(-p.WorkerTimeout))
	if out == stepNone && !episode {
		return stepNone, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE jobs SET unplaceable_since = $2, unplaceable_reason = $3, unplaceable_detail = $4,
		       unplaceable_episode_at = CASE WHEN $5::boolean THEN $6::timestamptz ELSE unplaceable_episode_at END
		WHERE id = $1;`, jobID, since, string(h.Reason), h.Detail, episode, row.now); err != nil {
		return 0, mapPgError(err)
	}
	if !episode {
		return out, nil
	}
	if err := insertAssignmentEvent(ctx, tx, jobID, domain.JobEventUnplaceable,
		storage.UnplaceableEventDetails(h.Reason, h.Detail, since, p.Timeout)); err != nil {
		return 0, err
	}
	switch out {
	case stepMarked:
		return stepMarkedAndEpisode, nil
	case stepRefreshed:
		return stepRefreshedAndEpisode, nil
	}
	return stepEpisode, nil
}

func failUnplaceableTx(ctx context.Context, tx pgx.Tx, jobID string, row unplaceableRow, p storage.UnplaceableParams) (stepOutcome, error) {
	h, err := holdableTx(ctx, tx, row.req, row.taskType, p.WorkerTimeout, p.Memory)
	if err != nil {
		return 0, err
	}
	deadline := row.now.Add(-p.Timeout)
	var reason domain.PlacementFailureReason
	var ureason domain.UnplaceableReason
	var detail string
	var since time.Time
	switch {
	case !h.Holdable && row.episode != nil && row.since != nil && !row.since.After(deadline):
		reason, ureason, detail, since = domain.FailureUnplaceable, h.Reason, h.Detail, *row.since
	case h.Holdable && row.since == nil && row.waiting != nil && !row.waiting.After(deadline):
		reason, ureason, detail, since = domain.FailureNotAdmitted, domain.UnplaceableNotAdmitted, storage.NotAdmittedDetail(p.Timeout), *row.waiting
	default:
		return stepNone, nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE jobs SET state = 'FAILED', updated_at = clock_timestamp(), not_before = NULL,
		       assigned_worker_id = NULL, assigned_at = NULL, assignment_expires_at = NULL, assigned_node_id = NULL,
		       unplaceable_since = $2, unplaceable_reason = $3, unplaceable_detail = $4,
		       unplaceable_episode_at = CASE WHEN $5::boolean THEN unplaceable_episode_at ELSE NULL END
		WHERE id = $1;`, jobID, since, string(ureason), detail, reason == domain.FailureUnplaceable); err != nil {
		return 0, mapPgError(err)
	}
	raw, err := json.Marshal(storage.PlacementFailedDetails(reason, ureason, detail, since, p.Timeout))
	if err != nil {
		return 0, fmt.Errorf("marshal JOB_FAILED details: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO job_events (job_id, event_type, from_state, to_state, details, created_at)
		VALUES ($1, $2, $3, 'FAILED', $4, clock_timestamp());`, jobID, domain.JobEventFailed, string(row.state), raw); err != nil {
		return 0, mapPgError(err)
	}
	return stepFailed, nil
}
