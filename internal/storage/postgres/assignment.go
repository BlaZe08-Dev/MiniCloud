package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/scheduler"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/jackc/pgx/v5"
)

// The PostgreSQL side of ADR-0017 (assignment-based round-robin, slice 5b). Every staleness and
// expiry comparison runs in SQL on the database clock (clock_timestamp(), the time at the
// statement), and the pass heartbeat is written with clock_timestamp() by the pass's last statement,
// so last_completed_at is the completion time of the pass. Go passes durations, never a wall-clock
// time, into those comparisons (implementation note 8).
//
// Lock order is the repository order, jobs -> workers -> attempts -> results -> job_events:
//   - the pass takes pg_try_advisory_xact_lock first (never waits), then jobs FOR UPDATE SKIP
//     LOCKED, then one worker row FOR UPDATE under lock_timeout per reservation, then reads
//     attempts without a lock, then writes jobs and job_events, then the cursors and the heartbeat;
//   - the claim takes jobs FOR UPDATE SKIP LOCKED, then the worker row FOR UPDATE, then inserts the
//     attempt and the event, exactly as DispatchNextJob.

var (
	_ storage.AssignmentRepository    = (*Repository)(nil)
	_ storage.AssignmentPassStaleness = (*Repository)(nil)
)

// AssignmentPassLockID is the fixed key of the assignment pass advisory lock (ADR-0017 Sections
// 2.1 and 4.2). It differs from the migrator's DefaultAdvisoryLockID, so a pass never waits on a
// migration and a migration never waits on a pass. Derived from "MCAssgn".
const AssignmentPassLockID int64 = 0x4d43417373676e

const (
	// assignmentPollWriteThrottleSeconds is the poll freshness throttle of ADR-0017 Section 2.2:
	// last_poll_at is written only when it is older than one second.
	assignmentPollWriteThrottleSeconds = 1.0

	// assignmentEventCandidateCap caps the candidate IDs in a JOB_ASSIGNED payload (ADR-0017
	// Section 2.1, INV-18). It is a constant, not configuration.
	assignmentEventCandidateCap = 10
)

// Every query below spells out the dispatch gate of DispatchNextJob (ADR-0017 C1, C20) on database
// time: state QUEUED, or RETRYING with not_before reached. The queries are complete literals,
// because TestPostgresRepository_Security_ASTCheck_NoDynamicSQLConcatenation forbids building SQL
// with string concatenation.

// touchPollSQL writes a HEALTHY worker's poll freshness, throttled (ADR-0017 Section 2.2).
const touchPollSQL = `
	UPDATE workers
	SET last_poll_at = clock_timestamp()
	WHERE id = $1
	  AND status = 'HEALTHY'
	  AND (last_poll_at IS NULL OR last_poll_at < clock_timestamp() - make_interval(secs => $2::double precision));`

// RecordPoll writes the poll freshness of a HEALTHY worker in its own statement, which holds no
// other lock (ADR-0017 Sections 2.2 and 4.3). An unknown worker is ErrWorkerNotFound and an
// UNHEALTHY one ErrWorkerUnhealthy; neither is written.
func (r *Repository) RecordPoll(ctx context.Context, workerID string) error {
	defer r.observe("RecordPoll", time.Now())
	tag, err := r.pool.Exec(ctx, touchPollSQL, workerID, assignmentPollWriteThrottleSeconds)
	if err != nil {
		return mapPgError(err)
	}
	if tag.RowsAffected() == 1 {
		return nil
	}
	var status string
	if err := r.pool.QueryRow(ctx, `SELECT status FROM workers WHERE id = $1;`, workerID).Scan(&status); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrWorkerNotFound
		}
		return mapPgError(err)
	}
	if status != string(domain.WorkerStatusHealthy) {
		return domain.ErrWorkerUnhealthy
	}
	return nil // throttled
}

// AssignmentPassState returns last_completed_at of the pass heartbeat row. Migration 000005
// creates the row with the migration time, so PostgreSQL never returns the zero time.
func (r *Repository) AssignmentPassState(ctx context.Context) (time.Time, error) {
	defer r.observe("AssignmentPassState", time.Now())
	var at time.Time
	if err := r.pool.QueryRow(ctx, `SELECT last_completed_at FROM assignment_pass_state WHERE singleton;`).Scan(&at); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return time.Time{}, nil
		}
		return time.Time{}, mapPgError(err)
	}
	return at.UTC(), nil
}

// AssignmentPassStale compares the pass heartbeat with the database clock (implementation note 8).
// A missing heartbeat row counts as stale.
func (r *Repository) AssignmentPassStale(ctx context.Context, threshold time.Duration) (bool, error) {
	defer r.observe("AssignmentPassStale", time.Now())
	var stale bool
	err := r.pool.QueryRow(ctx, `
		SELECT COALESCE(
			(SELECT last_completed_at < clock_timestamp() - make_interval(secs => $1::double precision)
			 FROM assignment_pass_state WHERE singleton),
			TRUE);`, threshold.Seconds()).Scan(&stale)
	if err != nil {
		return false, mapPgError(err)
	}
	return stale, nil
}

type revokeRow struct {
	jobID    string
	workerID string
	reason   string    // revoke reason without a lapse; "" means the window expired (lapse)
	now      time.Time // database time when the row was locked
}

// AssignQueuedJobs runs one assignment pass in one transaction (ADR-0017 Section 2.1): the
// advisory try-lock, then revoke, then reserve per task type, then the cursors and the heartbeat.
// A pass that cannot take the advisory lock returns Skipped and has read and written no row.
func (r *Repository) AssignQueuedJobs(ctx context.Context, p storage.AssignParams) (storage.AssignResult, error) {
	defer r.observe("AssignQueuedJobs", time.Now())
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return storage.AssignResult{}, mapPgError(err)
	}
	defer tx.Rollback(ctx)

	// N3: the first statement. It never blocks; false means another pass holds the lock.
	var locked bool
	if err := tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock($1);`, AssignmentPassLockID).Scan(&locked); err != nil {
		return storage.AssignResult{}, mapPgError(err)
	}
	if !locked {
		return storage.AssignResult{Skipped: true}, nil
	}
	// lock_timeout bounds the worker row lock of each reservation (Section 2.4). SKIP LOCKED on
	// jobs never waits.
	if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', $1, true);`, lockTimeoutSetting(r.sweepLockTimeout)); err != nil {
		return storage.AssignResult{}, mapPgError(err)
	}

	res := storage.AssignResult{CandidatesRead: make(map[string]int)}
	if err := assignRevoke(ctx, tx, p, &res); err != nil {
		return storage.AssignResult{}, err
	}
	cursors, err := assignReserve(ctx, tx, p, &res)
	if err != nil {
		return storage.AssignResult{}, err
	}

	for taskType, workerID := range cursors {
		if _, err := tx.Exec(ctx, `
			INSERT INTO assignment_cursor (task_type, last_worker_id, updated_at)
			VALUES ($1, $2, clock_timestamp())
			ON CONFLICT (task_type) DO UPDATE
			SET last_worker_id = EXCLUDED.last_worker_id, updated_at = EXCLUDED.updated_at;`, taskType, workerID); err != nil {
			return storage.AssignResult{}, mapPgError(err)
		}
	}
	// The pass heartbeat, as the last statement, on the database clock at that statement
	// (clock_timestamp(), not now(), which is the transaction start): last_completed_at is the
	// completion time of the pass (note 8, fix round 1).
	if _, err := tx.Exec(ctx, `
		INSERT INTO assignment_pass_state (singleton, last_completed_at) VALUES (TRUE, clock_timestamp())
		ON CONFLICT (singleton) DO UPDATE SET last_completed_at = EXCLUDED.last_completed_at;`); err != nil {
		return storage.AssignResult{}, mapPgError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return storage.AssignResult{}, mapPgError(err)
	}
	return res, nil
}

// assignRevoke clears at most p.BatchLimit reservations whose worker is no longer HEALTHY or no longer
// lists the job's task (ADR-0026 Section 8a.5; revoked, no lapse counted) or whose window has expired
// (lapsed), oldest job first (ADR-0017 Sections 1.3, 3.3 and 3.4). An expired reservation's lapse is
// counted unless the grace input suppresses it at the database time read with the row lock (Section
// 4.4, INV-9). Jobs are locked FOR UPDATE SKIP LOCKED; the workers row is read in the same statement
// without a lock.
func assignRevoke(ctx context.Context, tx pgx.Tx, p storage.AssignParams, res *storage.AssignResult) error {
	if p.BatchLimit <= 0 {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT j.id, j.assigned_worker_id,
		       CASE WHEN w.status IS DISTINCT FROM 'HEALTHY' THEN 'worker_unhealthy'
		            WHEN NOT (j.task_type = ANY(w.supported_tasks)) THEN 'task_withdrawn'
		            ELSE '' END,
		       clock_timestamp()
		FROM jobs j
		LEFT JOIN workers w ON w.id = j.assigned_worker_id
		WHERE j.assigned_worker_id IS NOT NULL
		  AND (w.status IS DISTINCT FROM 'HEALTHY' OR NOT (j.task_type = ANY(w.supported_tasks))
		       OR j.assignment_expires_at <= clock_timestamp())
		ORDER BY j.created_at ASC, j.id ASC
		LIMIT $1
		FOR UPDATE OF j SKIP LOCKED;`, p.BatchLimit)
	if err != nil {
		return mapPgError(err)
	}
	var revokes []revokeRow
	for rows.Next() {
		var rr revokeRow
		if err := rows.Scan(&rr.jobID, &rr.workerID, &rr.reason, &rr.now); err != nil {
			rows.Close()
			return mapPgError(err)
		}
		revokes = append(revokes, rr)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return mapPgError(err)
	}

	for _, rr := range revokes {
		if rr.reason != "" {
			if _, err := tx.Exec(ctx, `
				UPDATE jobs SET assigned_worker_id = NULL, assigned_at = NULL, assignment_expires_at = NULL, assigned_node_id = NULL
				WHERE id = $1;`, rr.jobID); err != nil {
				return mapPgError(err)
			}
			if err := insertAssignmentEvent(ctx, tx, rr.jobID, domain.JobEventAssignmentRevoked,
				map[string]any{"worker_id": rr.workerID, "reason": rr.reason}); err != nil {
				return err
			}
			res.Revoked++
			continue
		}
		// Grace gates lapse counting, never revocation (Section 4.4).
		counted := storage.LapseCounts(p, rr.now)
		var lapses int
		if err := tx.QueryRow(ctx, `
			UPDATE jobs SET assigned_worker_id = NULL, assigned_at = NULL, assignment_expires_at = NULL, assigned_node_id = NULL,
			                assignment_lapses = assignment_lapses + CASE WHEN $2::boolean THEN 1 ELSE 0 END
			WHERE id = $1
			RETURNING assignment_lapses;`, rr.jobID, counted).Scan(&lapses); err != nil {
			return mapPgError(err)
		}
		if err := insertAssignmentEvent(ctx, tx, rr.jobID, domain.JobEventAssignmentLapsed,
			map[string]any{"worker_id": rr.workerID, "lapses": lapses, "counted": counted}); err != nil {
			return err
		}
		if counted {
			res.Lapsed++
		} else {
			res.LapsedUncounted++
		}
	}
	return nil
}

// assignReserve reserves dispatchable unassigned jobs per task type in FIFO order (ADR-0017
// Sections 2.1 to 2.5). It returns the cursors this pass changed.
func assignReserve(ctx context.Context, tx pgx.Tx, p storage.AssignParams, res *storage.AssignResult) (map[string]string, error) {
	changed := make(map[string]string)
	if p.BatchLimit <= 0 {
		return changed, nil
	}

	// Task types in the order each first appears among the candidates (created_at, id), as the
	// in-memory pass orders them.
	typeRows, err := tx.Query(ctx, `
		SELECT task_type FROM (
			SELECT DISTINCT ON (task_type) task_type, created_at, id
			FROM jobs
			WHERE assigned_worker_id IS NULL AND assignment_lapses < $1 AND (state = 'QUEUED' OR (state = 'RETRYING' AND (not_before IS NULL OR not_before <= clock_timestamp())))
			ORDER BY task_type, created_at ASC, id ASC
		) heads
		ORDER BY created_at ASC, id ASC;`, p.MaxLapses)
	if err != nil {
		return nil, mapPgError(err)
	}
	var types []string
	for typeRows.Next() {
		var ty string
		if err := typeRows.Scan(&ty); err != nil {
			typeRows.Close()
			return nil, mapPgError(err)
		}
		types = append(types, ty)
	}
	typeRows.Close()
	if err := typeRows.Err(); err != nil {
		return nil, mapPgError(err)
	}

	// Workers whose row lock timed out are skipped for the rest of the pass (Section 2.4).
	skipped := make(map[string]bool)
	for _, ty := range types {
		cursor := ""
		var last *string
		err := tx.QueryRow(ctx, `SELECT last_worker_id FROM assignment_cursor WHERE task_type = $1;`, ty).Scan(&last)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return nil, mapPgError(err)
		}
		if last != nil {
			cursor = *last
		}

		// The per-type candidate read: at most BatchLimit, FIFO, SKIP LOCKED (D14). A job at the
		// lapse limit has left round-robin (implementation note 1). A job with requirements is a
		// candidate only if holdable(j) (ADR-0023 Section 3.5, option B'; the static filter, Section
		// 6.1.1): some present worker of the type has a node whose current hardware row could hold it
		// with nothing reserved.
		candidates, err := readPassCandidates(tx.Query(ctx, passCandidateSQL, ty, p.MaxLapses, p.BatchLimit,
			p.WorkerTimeout.Seconds(), p.Memory.Configured, p.Memory.MinFreeReserveMB, p.Memory.ReservePercent))
		if err != nil {
			return nil, err
		}
		res.CandidatesRead[ty] = len(candidates)

		// reserve runs the per-candidate rules over cands; once stops at the first reservation.
		// stopped is the early exit (E(t) empty).
		reserve := func(cands []passCandidate, once bool) (reserved int, stopped bool, err error) {
			for _, cand := range cands {
				jobID := cand.id
				selected, eligible, outcome, err := assignChooseWorker(ctx, tx, ty, cursor, p, skipped, cand)
				if err != nil {
					return reserved, false, err
				}
				if outcome == chooseNoWorkerForType {
					// E(t) is empty: the rest of this type's batch waits for the next pass (Section 2.5;
					// ADR-0023 Section 3.5 keeps the early exit).
					return reserved, true, nil
				}
				if outcome == chooseNoWorkerForJob {
					// E(t, j) is empty: this job is skipped, the next one may pass (ADR-0023 AM-2).
					continue
				}
				var expires time.Time
				if err := tx.QueryRow(ctx, `
				UPDATE jobs j
				SET assigned_worker_id = $2, assigned_at = c.n,
				    assignment_expires_at = c.n + make_interval(secs => $3::double precision),
				    assigned_node_id = CASE WHEN (j.req_memory_mb IS NOT NULL OR j.req_os IS NOT NULL OR j.req_arch IS NOT NULL) THEN (SELECT w.node_id FROM workers w WHERE w.id = $2) END,
				    waiting_since = CASE WHEN (j.req_memory_mb IS NOT NULL OR j.req_os IS NOT NULL OR j.req_arch IS NOT NULL) THEN c.n ELSE j.waiting_since END
				FROM (SELECT clock_timestamp() AS n) c
				WHERE j.id = $1
				RETURNING j.assignment_expires_at;`, jobID, selected, p.AcceptWindow.Seconds()).Scan(&expires); err != nil {
					return reserved, false, mapPgError(err)
				}
				capped := eligible
				if len(capped) > assignmentEventCandidateCap {
					capped = capped[:assignmentEventCandidateCap]
				}
				if err := insertAssignmentEvent(ctx, tx, jobID, domain.JobEventAssigned, map[string]any{
					"worker_id":       selected,
					"expires_at":      expires.UTC(),
					"policy":          domain.DispatchPolicyRoundRobin,
					"task_type":       ty,
					"cursor_before":   cursor,
					"selected":        selected,
					"candidates":      capped,
					"candidate_count": len(eligible),
					"reason":          "round_robin",
				}); err != nil {
					return reserved, false, err
				}
				cursor = selected
				changed[ty] = selected
				res.Reserved++
				reserved++
				if once {
					return reserved, false, nil
				}
			}
			return reserved, false, nil
		}

		reserved, stopped, err := reserve(candidates, false)
		if err != nil {
			return nil, err
		}
		// The backfill read (V2-3g): a full window in which nothing could be reserved may hide jobs
		// without requirements behind blocked demand jobs. Read those once, in the same order, and
		// reserve the first that passes. A short window hid nothing; an early exit means no worker.
		if reserved == 0 && !stopped && len(candidates) == p.BatchLimit {
			backfill, err := readPassCandidates(tx.Query(ctx, passBackfillSQL, ty, p.MaxLapses, p.BatchLimit))
			if err != nil {
				return nil, err
			}
			if _, _, err := reserve(backfill, true); err != nil {
				return nil, err
			}
		}
	}
	return changed, nil
}

// passCandidate is one job of the pass's candidate read, with its requirements (nil: none).
type passCandidate struct {
	id  string
	req *domain.Requirements
}

// readPassCandidates collects the rows of a pass candidate read (passCandidateSQL or passBackfillSQL).
func readPassCandidates(rows pgx.Rows, err error) ([]passCandidate, error) {
	if err != nil {
		return nil, mapPgError(err)
	}
	defer rows.Close()
	var out []passCandidate
	for rows.Next() {
		var c passCandidate
		var place jobPlacementScan
		if err := rows.Scan(&c.id, &place.memoryMB, &place.os, &place.arch); err != nil {
			return nil, mapPgError(err)
		}
		var j domain.Job
		place.apply(&j)
		c.req = j.Requirements
		out = append(out, c)
	}
	return out, mapPgError(rows.Err())
}

type chooseOutcome int

const (
	chooseSelected        chooseOutcome = iota
	chooseNoWorkerForType               // E(t) is empty: stop reading the type (early exit)
	chooseNoWorkerForJob                // E(t) is not, but E(t, j) is: skip the job
)

// assignChooseWorker makes one round-robin decision for task type ty (ADR-0017 Sections 2.3 and
// 2.4). It reads the eligible set E(t) (a snapshot); for a job with requirements it filters it to
// E(t, j) with the admission rules (ADR-0023 Sections 5.2 and 6, AM-1); it selects the successor of
// the cursor, then locks (the node for a demand job, then the worker) and re-runs eligibility and
// admission under the locks. A worker whose lock times out is skipped for the rest of the pass (on a
// node lock timeout, every worker of that node); a worker that fails a re-check or admission is
// dropped from this decision only. Either way the decision moves to the next successor. It returns
// the eligible set of the successful decision, sorted by ID in byte order, for the event payload.
// A job without requirements sees E(t, j) = E(t) and the decision of ADR-0017 unchanged (rule 0).
//
// Eligibility (Section 2.2), with $1 the task type, $2 the worker timeout and $3 the accept window
// in seconds and $4 domain.MaxReservationsPerWorker: HEALTHY, supports the type, fresh heartbeat,
// fresh poll, capacity left, and the real-slot rule of ADR-0020 Section 2.1: active PENDING or
// RUNNING attempts plus live (unexpired) reservations below the assignable slots (total_slots for a
// worker that declared executes_concurrently, otherwise 1; domain.AssignableSlots), and fewer than
// $4 live reservations (domain.CanReserve). The same predicate text appears in
// assignLockAndRecheck; the two copies must stay identical.
// Inside the pass transaction the reservation count also sees this pass's own reservations, so
// each reservation made earlier in the pass counts against the worker's slots. The snapshot read
// and the re-check under the lock use the same predicate.
func assignChooseWorker(ctx context.Context, tx pgx.Tx, ty, cursor string, p storage.AssignParams, skipped map[string]bool, cand passCandidate) (string, []string, chooseOutcome, error) {
	rows, err := tx.Query(ctx, `
		SELECT w.id, w.node_id, w.checks_resources FROM workers w
		WHERE
			w.status = 'HEALTHY'
			AND $1::text = ANY(w.supported_tasks)
			AND w.last_heartbeat_at > clock_timestamp() - make_interval(secs => $2::double precision)
			AND w.last_poll_at IS NOT NULL
			AND w.last_poll_at > clock_timestamp() - make_interval(secs => $3::double precision)
			AND w.total_slots - (SELECT COUNT(*) FROM attempts a WHERE a.worker_id = w.id AND a.state IN ('PENDING', 'RUNNING')) > 0
			AND (SELECT COUNT(*) FROM attempts a WHERE a.worker_id = w.id AND a.state IN ('PENDING', 'RUNNING'))
			    + (SELECT COUNT(*) FROM jobs rj WHERE rj.assigned_worker_id = w.id AND rj.assignment_expires_at > clock_timestamp())
			    < (CASE WHEN w.executes_concurrently THEN w.total_slots ELSE 1 END)
			AND (SELECT COUNT(*) FROM jobs rj WHERE rj.assigned_worker_id = w.id AND rj.assignment_expires_at > clock_timestamp()) < $4;`,
		ty, p.WorkerTimeout.Seconds(), p.AcceptWindow.Seconds(), domain.MaxReservationsPerWorker)
	if err != nil {
		return "", nil, 0, mapPgError(err)
	}
	type placement struct {
		node   *string
		checks bool
	}
	var eligible []string
	workers := map[string]placement{}
	for rows.Next() {
		var id string
		var pl placement
		if err := rows.Scan(&id, &pl.node, &pl.checks); err != nil {
			rows.Close()
			return "", nil, 0, mapPgError(err)
		}
		if !skipped[id] {
			eligible = append(eligible, id)
			workers[id] = pl
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return "", nil, 0, mapPgError(err)
	}
	sort.Strings(eligible)
	if len(eligible) == 0 {
		return "", nil, chooseNoWorkerForType, nil
	}
	notFound := chooseNoWorkerForType // zero requirements: a decision with no worker left stops the type, as before
	if !cand.req.IsEmpty() {
		notFound = chooseNoWorkerForJob
		// E(t, j): the admission rules on the snapshot. A refusal drops the worker from this job only.
		var admitted []string
		for _, id := range eligible {
			pl := workers[id]
			ok, err := admitTx(ctx, tx, cand.id, cand.req, id, pl.node, pl.checks, p.Memory, p.Cooldown)
			if err != nil {
				return "", nil, 0, err
			}
			if ok {
				admitted = append(admitted, id)
			}
		}
		eligible = admitted
	}

	remaining := append([]string(nil), eligible...)
	for len(remaining) > 0 {
		next, ok := scheduler.NextAfterCursor(cursor, remaining)
		if !ok {
			break
		}
		outcome, err := assignLockAndRecheck(ctx, tx, next, ty, p, cand, workers[next].node)
		if err != nil {
			return "", nil, 0, err
		}
		if outcome == recheckEligible {
			return next, eligible, chooseSelected, nil
		}
		drop := []string{next}
		switch outcome {
		case recheckLockTimeout:
			skipped[next] = true
		case recheckNodeLockTimeout:
			// Every worker of that node is skipped for the rest of the pass.
			ids, err := workersOnNodeTx(ctx, tx, *workers[next].node)
			if err != nil {
				return "", nil, 0, err
			}
			for _, id := range ids {
				skipped[id] = true
			}
			drop = append(drop, ids...)
		}
		for _, id := range drop {
			remaining = removeString(remaining, id)
			eligible = removeString(eligible, id)
		}
	}
	return "", nil, notFound, nil
}

// workersOnNodeTx lists the workers whose node is nodeID.
func workersOnNodeTx(ctx context.Context, tx pgx.Tx, nodeID string) ([]string, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM workers WHERE node_id = $1;`, nodeID)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, mapPgError(err)
		}
		ids = append(ids, id)
	}
	return ids, mapPgError(rows.Err())
}

type recheckOutcome int

const (
	recheckEligible recheckOutcome = iota
	recheckIneligible
	recheckLockTimeout
	recheckNodeLockTimeout
)

// assignLockAndRecheck takes the locks of one decision inside a savepoint, so a lock timeout rolls
// back only that savepoint and the pass transaction stays usable. For a job with memory demand it
// first locks the worker's node (nodes FOR NO KEY UPDATE, ADR-0023 Section 5.4), then the worker
// row, and re-reads workers.node_id: a worker that moved to another node since the snapshot is
// dropped from this decision, and the savepoint rollback releases both locks. Under the locks it
// re-reads the eligibility, including a fresh read of the worker's attempts (ADR-0017 Section 4.3),
// and, for a job with requirements, re-runs rules 1 to 6 (ADR-0023 Section 5.4).
func assignLockAndRecheck(ctx context.Context, tx pgx.Tx, workerID, ty string, p storage.AssignParams, cand passCandidate, node *string) (recheckOutcome, error) {
	sp, err := tx.Begin(ctx)
	if err != nil {
		return 0, mapPgError(err)
	}
	if cand.req.DemandMB() > 0 && node != nil {
		var id string
		err := sp.QueryRow(ctx, `SELECT id FROM nodes WHERE id = $1 FOR NO KEY UPDATE;`, *node).Scan(&id)
		if err != nil {
			_ = sp.Rollback(ctx)
			if isLockNotAvailable(err) {
				return recheckNodeLockTimeout, nil
			}
			if errors.Is(err, pgx.ErrNoRows) {
				return recheckIneligible, nil
			}
			return 0, mapPgError(err)
		}
	}
	var id string
	var lockedNode *string
	var checks bool
	err = sp.QueryRow(ctx, `SELECT id, node_id, checks_resources FROM workers WHERE id = $1 FOR UPDATE;`, workerID).Scan(&id, &lockedNode, &checks)
	if err != nil {
		_ = sp.Rollback(ctx)
		if isLockNotAvailable(err) {
			return recheckLockTimeout, nil
		}
		if errors.Is(err, pgx.ErrNoRows) {
			return recheckIneligible, nil
		}
		return 0, mapPgError(err)
	}
	if !cand.req.IsEmpty() && !sameNode(node, lockedNode) {
		// Re-registered to another node since the snapshot: release both locks, drop for this decision.
		if err := sp.Rollback(ctx); err != nil {
			return 0, mapPgError(err)
		}
		return recheckIneligible, nil
	}
	if err := sp.Commit(ctx); err != nil {
		return 0, mapPgError(err)
	}
	var eligible bool
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM workers w
			WHERE w.id = $5 AND
			w.status = 'HEALTHY'
			AND $1::text = ANY(w.supported_tasks)
			AND w.last_heartbeat_at > clock_timestamp() - make_interval(secs => $2::double precision)
			AND w.last_poll_at IS NOT NULL
			AND w.last_poll_at > clock_timestamp() - make_interval(secs => $3::double precision)
			AND w.total_slots - (SELECT COUNT(*) FROM attempts a WHERE a.worker_id = w.id AND a.state IN ('PENDING', 'RUNNING')) > 0
			AND (SELECT COUNT(*) FROM attempts a WHERE a.worker_id = w.id AND a.state IN ('PENDING', 'RUNNING'))
			    + (SELECT COUNT(*) FROM jobs rj WHERE rj.assigned_worker_id = w.id AND rj.assignment_expires_at > clock_timestamp())
			    < (CASE WHEN w.executes_concurrently THEN w.total_slots ELSE 1 END)
			AND (SELECT COUNT(*) FROM jobs rj WHERE rj.assigned_worker_id = w.id AND rj.assignment_expires_at > clock_timestamp()) < $4);`,
		ty, p.WorkerTimeout.Seconds(), p.AcceptWindow.Seconds(), domain.MaxReservationsPerWorker, workerID).Scan(&eligible)
	if err != nil {
		return 0, mapPgError(err)
	}
	if !eligible {
		return recheckIneligible, nil
	}
	if ok, err := admitTx(ctx, tx, cand.id, cand.req, workerID, lockedNode, checks, p.Memory, p.Cooldown); err != nil || !ok {
		return recheckIneligible, err
	}
	return recheckEligible, nil
}

func removeString(list []string, s string) []string {
	out := list[:0:0]
	for _, v := range list {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}

func insertAssignmentEvent(ctx context.Context, tx pgx.Tx, jobID string, eventType domain.JobEventType, details map[string]any) error {
	raw, err := json.Marshal(details)
	if err != nil {
		return fmt.Errorf("marshal %s details: %w", eventType, err)
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO job_events (job_id, event_type, details, created_at)
		VALUES ($1, $2, $3, clock_timestamp());`, jobID, eventType, raw); err != nil {
		return mapPgError(err)
	}
	return nil
}

// ClaimForPoll claims a job for a poll by workerID (ADR-0017 Sections 3.2 and 3.5) in one
// transaction through the dispatch core of DispatchNextJob: the own live reservation first, then
// the fallback arms in FIFO order (the lapse arm, and the age arm, which needs opts.AgeArmOpen,
// the job dispatchable for FallbackAge and the pass silent for FallbackAge, both on database
// time). Error precedence matches the in-memory repository: ErrWorkerNotFound,
// ErrWorkerUnhealthy, ErrWorkerNoCapacity, then ErrNoQueuedJobs.
func (r *Repository) ClaimForPoll(ctx context.Context, workerID string, opts storage.ClaimOptions) (*storage.AssignedClaim, error) {
	defer r.observe("ClaimForPoll", time.Now())
	var (
		statusStr      string
		availableSlots int
		supportedTasks []string
	)
	err := r.pool.QueryRow(ctx, `SELECT status, available_slots, supported_tasks FROM worker_capacity WHERE id = $1;`, workerID).
		Scan(&statusStr, &availableSlots, &supportedTasks)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrWorkerNotFound
		}
		return nil, mapPgError(err)
	}
	if statusStr != string(domain.WorkerStatusHealthy) {
		return nil, domain.ErrWorkerUnhealthy
	}
	if availableSlots <= 0 {
		// The poll still reached a HEALTHY worker: record its freshness (Section 2.2).
		if _, err := r.pool.Exec(ctx, touchPollSQL, workerID, assignmentPollWriteThrottleSeconds); err != nil {
			return nil, mapPgError(err)
		}
		return nil, domain.ErrWorkerNoCapacity
	}

	claim, err := r.claimTx(ctx, workerID, supportedTasks, opts)
	if errors.Is(err, domain.ErrNoQueuedJobs) {
		// A 204 poll: the freshness write is its own statement and holds no other lock (Section 4.3).
		if _, werr := r.pool.Exec(ctx, touchPollSQL, workerID, assignmentPollWriteThrottleSeconds); werr != nil {
			return nil, mapPgError(werr)
		}
	}
	return claim, err
}

func (r *Repository) claimTx(ctx context.Context, workerID string, supportedTasks []string, opts storage.ClaimOptions) (*storage.AssignedClaim, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer tx.Rollback(ctx)

	own, revoked, err := r.ownArmTx(ctx, tx, workerID, supportedTasks)
	if err != nil {
		return nil, err
	}
	if !revoked {
		claim, err := r.claimRestTx(ctx, tx, workerID, supportedTasks, opts, own)
		if err != nil {
			return nil, err
		}
		if err := tx.Commit(ctx); err != nil {
			return nil, mapPgError(err)
		}
		return claim, nil
	}
	// A node_changed revoke is kept whatever the fallback arms find (ADR-0023 Section 5.4): they run
	// in a savepoint, and only the savepoint is rolled back when they claim nothing or fail.
	sp, err := tx.Begin(ctx)
	if err != nil {
		return nil, mapPgError(err)
	}
	claim, cerr := r.claimRestTx(ctx, sp, workerID, supportedTasks, opts, nil)
	if cerr != nil {
		if err := sp.Rollback(ctx); err != nil {
			return nil, mapPgError(err)
		}
	} else if err := sp.Commit(ctx); err != nil {
		return nil, mapPgError(err)
	}
	if err := tx.Commit(ctx); err != nil {
		return nil, mapPgError(err)
	}
	return claim, cerr
}

// claimJob is the job a claim arm selected and locked, with the node its attempt records.
type claimJob struct {
	job      domain.Job
	state    string
	byLapses bool
	// node is attempts.node_id of the claim (nil for a job without requirements). checkNode asks
	// the worker-lock step to verify that the worker is still on node (a re-registration in between
	// ends the claim with ErrNoQueuedJobs; the next poll sees the new node).
	node      *string
	checkNode bool
}

// ownArmTx is the own-arm read (ADR-0017 Section 3.2 step 1; ADR-0023 Section 5.4): the worker's
// live reservation, locked SKIP LOCKED. The reservation holds the capacity, so no admission runs.
// If assigned_node_id is set and differs from the worker's current node, the reservation is not
// honoured: it is cleared (assigned_node_id too, assignment_lapses unchanged) with
// JOB_ASSIGNMENT_REVOKED {worker_id, reason: "node_changed"}, and revoked is true. Otherwise, for a
// job with memory demand, the reservation's node is locked (nodes before workers). The attempt
// snapshots the reservation's node.
func (r *Repository) ownArmTx(ctx context.Context, tx pgx.Tx, workerID string, supportedTasks []string) (*claimJob, bool, error) {
	var c claimJob
	var assigned *string
	var place jobPlacementScan
	err := tx.QueryRow(ctx, `
		SELECT id, task_type, payload, state, max_attempts, timeout_seconds, created_at, updated_at,
		       assigned_node_id, req_memory_mb::bigint, req_os, req_arch
		FROM jobs
		WHERE assigned_worker_id = $1
		  AND assignment_expires_at > clock_timestamp()
		  AND task_type = ANY($2::text[])
		  AND (state = 'QUEUED' OR (state = 'RETRYING' AND (not_before IS NULL OR not_before <= clock_timestamp())))
		ORDER BY created_at ASC, id ASC
		LIMIT 1
		FOR UPDATE SKIP LOCKED;`, workerID, supportedTasks).
		Scan(&c.job.ID, &c.job.TaskType, &c.job.Payload, &c.state, &c.job.MaxAttempts, &c.job.TimeoutSeconds, &c.job.CreatedAt, &c.job.UpdatedAt,
			&assigned, &place.memoryMB, &place.os, &place.arch)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, mapPgError(err)
	}
	place.apply(&c.job)
	if c.job.Requirements.IsEmpty() || assigned == nil {
		return &c, false, nil // no node check applies
	}
	current, _, err := workerPlacementTx(ctx, tx, workerID)
	if err != nil {
		return nil, false, err
	}
	if !sameNode(current, assigned) {
		if _, err := tx.Exec(ctx, `
			UPDATE jobs SET assigned_worker_id = NULL, assigned_at = NULL, assignment_expires_at = NULL, assigned_node_id = NULL
			WHERE id = $1;`, c.job.ID); err != nil {
			return nil, false, mapPgError(err)
		}
		if err := insertAssignmentEvent(ctx, tx, c.job.ID, domain.JobEventAssignmentRevoked,
			map[string]any{"worker_id": workerID, "reason": "node_changed"}); err != nil {
			return nil, false, err
		}
		return nil, true, nil
	}
	if c.job.Requirements.DemandMB() > 0 {
		ok, err := lockNodeTx(ctx, tx, *assigned, r.sweepLockTimeout)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, domain.ErrNoQueuedJobs
		}
	}
	c.node, c.checkNode = assigned, true
	return &c, false, nil
}

// claimScanArgs selects the arm of claimScanTx: fifo is DispatchNextJob (assignment columns ignored,
// INV-12); otherwise the round-robin fallback arms (lapses, or age with ageArmOpen).
type claimScanArgs struct {
	fifo          bool
	maxLapses     int
	ageArmOpen    bool
	fallbackAge   time.Duration
	memory        domain.MemoryHeadroom
	cooldown      time.Duration
	workerTimeout time.Duration
	limit         int
}

// claimScanTx is the bounded claim scan of ADR-0023 Sections 3.6 and 5.4 (INV-12r for fifo_pull,
// INV-14 as amended for the fallback arms). It reads at most args.limit candidate IDs without
// locks, in created_at, id order, statically filtered by holdable(j); then, one at a time, each in
// its own savepoint, locks the candidate FOR UPDATE SKIP LOCKED with the arm re-checked and runs
// rules 0 to 6 for this worker. The first candidate that passes is returned, still locked; a
// candidate that is locked elsewhere or refused is released by rolling back its savepoint. Before
// the first candidate with memory demand, the worker's node is locked FOR NO KEY UPDATE under
// lock_timeout, once, held to commit; a timeout ends the scan with ErrNoQueuedJobs (a 204). Taking
// a job lock after the node lock cannot deadlock: SKIP LOCKED never waits.
func (r *Repository) claimScanTx(ctx context.Context, tx pgx.Tx, workerID string, supportedTasks []string, a claimScanArgs) (*claimJob, error) {
	node, checks, err := workerPlacementTx(ctx, tx, workerID)
	if err != nil {
		return nil, err
	}
	limit := storage.ClaimScanLimit(a.limit)
	nodeLocked := false
	// scan reads candidates and claims the first that passes rules 0 to 6; n is the rows read.
	scan := func(rows pgx.Rows, err error) (*claimJob, int, error) {
		if err != nil {
			return nil, 0, mapPgError(err)
		}
		type scanned struct {
			id  string
			req *domain.Requirements
		}
		var cands []scanned
		for rows.Next() {
			var sc scanned
			var place jobPlacementScan
			if err := rows.Scan(&sc.id, &place.memoryMB, &place.os, &place.arch); err != nil {
				rows.Close()
				return nil, 0, mapPgError(err)
			}
			var j domain.Job
			place.apply(&j)
			sc.req = j.Requirements
			cands = append(cands, sc)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, 0, mapPgError(err)
		}

		for _, sc := range cands {
			if sc.req.DemandMB() > 0 && node != nil && !nodeLocked {
				ok, err := lockNodeTx(ctx, tx, *node, r.sweepLockTimeout)
				if err != nil {
					return nil, 0, err
				}
				if !ok {
					return nil, 0, domain.ErrNoQueuedJobs
				}
				nodeLocked = true
			}
			sp, err := tx.Begin(ctx)
			if err != nil {
				return nil, 0, mapPgError(err)
			}
			var c claimJob
			err = sp.QueryRow(ctx, claimScanLockSQL, sc.id, a.fifo, a.maxLapses, a.ageArmOpen, a.fallbackAge.Seconds()).
				Scan(&c.job.ID, &c.job.TaskType, &c.job.Payload, &c.state, &c.job.MaxAttempts, &c.job.TimeoutSeconds, &c.job.CreatedAt, &c.job.UpdatedAt, &c.byLapses)
			if errors.Is(err, pgx.ErrNoRows) {
				if err := sp.Rollback(ctx); err != nil {
					return nil, 0, mapPgError(err)
				}
				continue // locked by another claim, or no longer claimable by this arm
			}
			if err != nil {
				_ = sp.Rollback(ctx)
				return nil, 0, mapPgError(err)
			}
			c.job.Requirements = sc.req
			ok, err := admitTx(ctx, sp, sc.id, sc.req, workerID, node, checks, a.memory, a.cooldown)
			if err != nil {
				_ = sp.Rollback(ctx)
				return nil, 0, err
			}
			if !ok {
				if err := sp.Rollback(ctx); err != nil {
					return nil, 0, mapPgError(err)
				}
				continue
			}
			if err := sp.Commit(ctx); err != nil {
				return nil, 0, mapPgError(err)
			}
			if !sc.req.IsEmpty() {
				c.node, c.checkNode = node, true
			}
			return &c, len(cands), nil
		}
		return nil, len(cands), nil
	}

	c, n, err := scan(tx.Query(ctx, claimScanReadSQL, supportedTasks, a.fifo, a.maxLapses, a.ageArmOpen, a.fallbackAge.Seconds(),
		a.workerTimeout.Seconds(), a.memory.Configured, a.memory.MinFreeReserveMB, a.memory.ReservePercent, limit))
	if err != nil || c != nil {
		return c, err
	}
	// The backfill read (V2-3g): a full window with nothing claimable may hide jobs without
	// requirements behind blocked demand jobs. Read those once, same arm and order; a short window
	// hid nothing.
	if n == limit {
		c, _, err = scan(tx.Query(ctx, claimScanBackfillSQL, supportedTasks, a.fifo, a.maxLapses, a.ageArmOpen, a.fallbackAge.Seconds(), limit))
		if err != nil || c != nil {
			return c, err
		}
	}
	return nil, domain.ErrNoQueuedJobs
}

// passCandidateSQL is the pass's per-type candidate read ($1 type, $2 max lapses, $3 batch limit,
// $4 to $7 the holdable inputs).
const passCandidateSQL = `
			SELECT j.id, j.req_memory_mb::bigint, j.req_os, j.req_arch FROM jobs j
			WHERE j.task_type = $1 AND j.assigned_worker_id IS NULL AND j.assignment_lapses < $2 AND (j.state = 'QUEUED' OR (j.state = 'RETRYING' AND (j.not_before IS NULL OR j.not_before <= clock_timestamp())))
			  AND ((j.req_memory_mb IS NULL AND j.req_os IS NULL AND j.req_arch IS NULL) OR EXISTS (
				SELECT 1 FROM workers hw
				CROSS JOIN LATERAL (SELECT nh.os, nh.arch, nh.memory_total_bytes FROM node_hardware nh
				                    WHERE nh.node_id = hw.node_id ORDER BY nh.version DESC LIMIT 1) hh
				WHERE hw.status = 'HEALTHY'
				  AND hw.last_heartbeat_at > clock_timestamp() - make_interval(secs => $4::double precision)
				  AND j.task_type = ANY(hw.supported_tasks)
				  AND (j.req_os IS NULL OR hh.os = j.req_os)
				  AND (j.req_arch IS NULL OR hh.arch = j.req_arch)
				  AND (j.req_memory_mb IS NULL OR ($5::boolean AND hw.checks_resources AND hh.memory_total_bytes IS NOT NULL
				       AND j.req_memory_mb::bigint <= hh.memory_total_bytes / 1048576
				           - ceil(GREATEST($6::bigint * 1048576, ceil(hh.memory_total_bytes * $7::bigint / 100.0)) / 1048576.0)::bigint))))
			ORDER BY j.created_at ASC, j.id ASC
			LIMIT $3
			FOR UPDATE OF j SKIP LOCKED;`

// claimScanReadSQL reads the scan's candidates without locks. $2 true is fifo_pull (no arm
// predicate); otherwise the fallback arms: no live reservation, and the lapse limit ($3) or the age
// arm ($4 open, dispatchable and pass silent for $5 seconds). The last clause is holdable(j) with
// $6 the worker timeout and $7 to $9 the memory settings; $10 is B.
const claimScanReadSQL = `
	SELECT j.id, j.req_memory_mb::bigint, j.req_os, j.req_arch FROM jobs j
	WHERE j.task_type = ANY($1::text[])
	  AND (j.state = 'QUEUED' OR (j.state = 'RETRYING' AND (j.not_before IS NULL OR j.not_before <= clock_timestamp())))
	  AND ($2::boolean OR ((j.assigned_worker_id IS NULL OR j.assignment_expires_at <= clock_timestamp())
	       AND (j.assignment_lapses >= $3
	            OR ($4::boolean
	                AND GREATEST(j.created_at, COALESCE(j.not_before, j.created_at))
	                    <= clock_timestamp() - make_interval(secs => $5::double precision)
	                AND (SELECT last_completed_at FROM assignment_pass_state WHERE singleton)
	                    <= clock_timestamp() - make_interval(secs => $5::double precision)))))
	  AND ((j.req_memory_mb IS NULL AND j.req_os IS NULL AND j.req_arch IS NULL) OR EXISTS (
		SELECT 1 FROM workers hw
		CROSS JOIN LATERAL (SELECT nh.os, nh.arch, nh.memory_total_bytes FROM node_hardware nh
		                    WHERE nh.node_id = hw.node_id ORDER BY nh.version DESC LIMIT 1) hh
		WHERE hw.status = 'HEALTHY'
		  AND hw.last_heartbeat_at > clock_timestamp() - make_interval(secs => $6::double precision)
		  AND j.task_type = ANY(hw.supported_tasks)
		  AND (j.req_os IS NULL OR hh.os = j.req_os)
		  AND (j.req_arch IS NULL OR hh.arch = j.req_arch)
		  AND (j.req_memory_mb IS NULL OR ($7::boolean AND hw.checks_resources AND hh.memory_total_bytes IS NOT NULL
		       AND j.req_memory_mb::bigint <= hh.memory_total_bytes / 1048576
		           - ceil(GREATEST($8::bigint * 1048576, ceil(hh.memory_total_bytes * $9::bigint / 100.0)) / 1048576.0)::bigint))))
	ORDER BY j.created_at ASC, j.id ASC
	LIMIT $10;`

// passBackfillSQL is passCandidateSQL restricted to jobs without requirements (V2-3g), with holdable(j)
// dropped because such a job is always holdable ($1 type, $2 max lapses, $3 batch limit).
const passBackfillSQL = `
			SELECT j.id, j.req_memory_mb::bigint, j.req_os, j.req_arch FROM jobs j
			WHERE j.task_type = $1 AND j.assigned_worker_id IS NULL AND j.assignment_lapses < $2 AND (j.state = 'QUEUED' OR (j.state = 'RETRYING' AND (j.not_before IS NULL OR j.not_before <= clock_timestamp())))
			  AND j.req_memory_mb IS NULL AND j.req_os IS NULL AND j.req_arch IS NULL
			ORDER BY j.created_at ASC, j.id ASC
			LIMIT $3
			FOR UPDATE OF j SKIP LOCKED;`

// claimScanBackfillSQL is claimScanReadSQL restricted to jobs without requirements (V2-3g), with
// holdable(j) dropped because such a job is always holdable ($1 to $5 as claimScanReadSQL, $6 is B).
const claimScanBackfillSQL = `
	SELECT j.id, j.req_memory_mb::bigint, j.req_os, j.req_arch FROM jobs j
	WHERE j.task_type = ANY($1::text[])
	  AND (j.state = 'QUEUED' OR (j.state = 'RETRYING' AND (j.not_before IS NULL OR j.not_before <= clock_timestamp())))
	  AND ($2::boolean OR ((j.assigned_worker_id IS NULL OR j.assignment_expires_at <= clock_timestamp())
	       AND (j.assignment_lapses >= $3
	            OR ($4::boolean
	                AND GREATEST(j.created_at, COALESCE(j.not_before, j.created_at))
	                    <= clock_timestamp() - make_interval(secs => $5::double precision)
	                AND (SELECT last_completed_at FROM assignment_pass_state WHERE singleton)
	                    <= clock_timestamp() - make_interval(secs => $5::double precision)))))
	  AND j.req_memory_mb IS NULL AND j.req_os IS NULL AND j.req_arch IS NULL
	ORDER BY j.created_at ASC, j.id ASC
	LIMIT $6;`

// claimScanLockSQL locks one scan candidate, re-checking that it is still dispatchable and still
// claimable by the arm (same $2 to $5 as claimScanReadSQL).
const claimScanLockSQL = `
	SELECT id, task_type, payload, state, max_attempts, timeout_seconds, created_at, updated_at, (assignment_lapses >= $3)
	FROM jobs
	WHERE id = $1
	  AND (state = 'QUEUED' OR (state = 'RETRYING' AND (not_before IS NULL OR not_before <= clock_timestamp())))
	  AND ($2::boolean OR ((assigned_worker_id IS NULL OR assignment_expires_at <= clock_timestamp())
	       AND (assignment_lapses >= $3
	            OR ($4::boolean
	                AND GREATEST(created_at, COALESCE(not_before, created_at))
	                    <= clock_timestamp() - make_interval(secs => $5::double precision)
	                AND (SELECT last_completed_at FROM assignment_pass_state WHERE singleton)
	                    <= clock_timestamp() - make_interval(secs => $5::double precision)))))
	FOR UPDATE SKIP LOCKED;`

// claimRestTx finishes a round-robin claim: the own-arm job if there is one, else the fallback scan,
// then the worker lock and its re-checks, the attempt, the job update and the event. It does not
// commit.
func (r *Repository) claimRestTx(ctx context.Context, tx pgx.Tx, workerID string, supportedTasks []string, opts storage.ClaimOptions, own *claimJob) (*storage.AssignedClaim, error) {
	policy := domain.DispatchPolicyRoundRobin
	reason := ""
	c := own
	if c == nil {
		// Arm 2: fallback (Section 3.2 step 2). No live reservation of anyone, and either the lapse
		// limit, or the age arm: this poll's own refresh failed, the job has been dispatchable for
		// FallbackAge and the pass has been silent for FallbackAge.
		var err error
		c, err = r.claimScanTx(ctx, tx, workerID, supportedTasks, claimScanArgs{
			maxLapses: opts.MaxLapses, ageArmOpen: opts.AgeArmOpen, fallbackAge: opts.FallbackAge,
			memory: opts.Memory, cooldown: opts.Cooldown, workerTimeout: opts.WorkerTimeout, limit: opts.BatchLimit,
		})
		if err != nil {
			return nil, err
		}
		policy = domain.DispatchPolicyRoundRobinFallback
		reason = domain.FallbackReasonAge
		if c.byLapses {
			reason = domain.FallbackReasonLapses
		}
	}
	job := c.job
	jobState := c.state
	job.State = domain.JobState(jobState)
	fromState := jobState
	if err := domain.ValidateJobTransition(job.State, domain.StateRunning); err != nil {
		return nil, err
	}

	// Worker row lock (jobs is already locked) and the re-checks under it, as DispatchNextJob.
	var (
		totalSlots   int
		workerStatus string
		lockedTasks  []string
		concurrent   bool
	)
	var lockedNode *string
	err := tx.QueryRow(ctx, `SELECT total_slots, status, supported_tasks, executes_concurrently, node_id FROM workers WHERE id = $1 FOR UPDATE;`, workerID).
		Scan(&totalSlots, &workerStatus, &lockedTasks, &concurrent, &lockedNode)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrWorkerNotFound
		}
		return nil, mapPgError(err)
	}
	if workerStatus != string(domain.WorkerStatusHealthy) {
		return nil, domain.ErrWorkerUnhealthy
	}
	supported := false
	for _, st := range lockedTasks {
		if st == job.TaskType {
			supported = true
			break
		}
	}
	if !supported {
		return nil, domain.ErrWorkerTaskUnsupported
	}
	if c.checkNode && !sameNode(c.node, lockedNode) {
		return nil, domain.ErrNoQueuedJobs // re-registered to another node since the arm's read
	}
	if !c.checkNode && !c.job.Requirements.IsEmpty() {
		c.node = lockedNode // own arm with assigned_node_id NULL: the worker's node, read under its lock
	}
	var activeWorkerAttempts int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM attempts WHERE worker_id = $1 AND state IN ('PENDING', 'RUNNING');`, workerID).Scan(&activeWorkerAttempts); err != nil {
		return nil, mapPgError(err)
	}
	if totalSlots-activeWorkerAttempts <= 0 {
		return nil, domain.ErrWorkerNoCapacity
	}
	if policy == domain.DispatchPolicyRoundRobinFallback {
		// A fallback claim never makes active + live reservations exceed the assignable slots
		// (ADR-0020 Section 2.4). The own arm needs no such check: it turns a reservation, already
		// counted, into an attempt.
		var reserved int
		if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM jobs WHERE assigned_worker_id = $1 AND assignment_expires_at > clock_timestamp();`, workerID).Scan(&reserved); err != nil {
			return nil, mapPgError(err)
		}
		if !domain.HasFallbackRoom(domain.AssignableSlots(concurrent, totalSlots), activeWorkerAttempts, reserved) {
			return nil, domain.ErrWorkerNoCapacity
		}
	}
	var activeJobAttempts int
	if err := tx.QueryRow(ctx, `SELECT COUNT(*) FROM attempts WHERE job_id = $1 AND state IN ('PENDING', 'RUNNING');`, job.ID).Scan(&activeJobAttempts); err != nil {
		return nil, mapPgError(err)
	}
	if activeJobAttempts > 0 {
		return nil, domain.ErrInvalidRequest
	}
	// The claim's freshness write, inside the claim transaction under the worker row lock (Section 2.2).
	if _, err := tx.Exec(ctx, touchPollSQL, workerID, assignmentPollWriteThrottleSeconds); err != nil {
		return nil, mapPgError(err)
	}

	var nextAttemptNo int
	if err := tx.QueryRow(ctx, `SELECT COALESCE(MAX(attempt_no), 0) + 1 FROM attempts WHERE job_id = $1;`, job.ID).Scan(&nextAttemptNo); err != nil {
		return nil, mapPgError(err)
	}
	rawLeaseToken, err := domain.NewLeaseToken()
	if err != nil {
		return nil, fmt.Errorf("failed to generate secure lease token: %w", err)
	}
	tokenHash := domain.HashLeaseToken(rawLeaseToken)
	attemptID := fmt.Sprintf("att_%s_%d", job.ID, nextAttemptNo)

	var startedAt, leaseExpiresAt time.Time
	err = tx.QueryRow(ctx, `
		INSERT INTO attempts (id, job_id, attempt_no, worker_id, lease_token_hash, state, started_at, lease_expires_at,
		                      node_id, demand_memory_mb)
		VALUES ($1, $2, $3, $4, $5, 'RUNNING', clock_timestamp(),
		        clock_timestamp() + make_interval(secs => $6::double precision),
		        $7, (SELECT j.req_memory_mb FROM jobs j WHERE j.id = $2))
		RETURNING started_at, lease_expires_at;`,
		attemptID, job.ID, nextAttemptNo, workerID, tokenHash, r.leaseDuration.Seconds(), c.node).Scan(&startedAt, &leaseExpiresAt)
	if err != nil {
		return nil, mapPgError(err)
	}

	// The claim: RUNNING, reservation cleared, lapses reset, the fallback reason recorded (never
	// cleared). The state predicate guards the transition (INV-1, INV-8).
	var reasonParam *string
	if reason != "" {
		reasonParam = &reason
	}
	var updatedAt time.Time
	var fallbackReason *string
	err = tx.QueryRow(ctx, `
		UPDATE jobs
		SET state = 'RUNNING', current_attempt_id = $2, not_before = NULL, updated_at = clock_timestamp(),
		    assigned_worker_id = NULL, assigned_at = NULL, assignment_expires_at = NULL, assignment_lapses = 0,
		    assigned_node_id = NULL, assignment_fallback_reason = COALESCE($3, assignment_fallback_reason),
		    unplaceable_since = NULL, unplaceable_reason = NULL, unplaceable_detail = NULL, unplaceable_episode_at = NULL,
		    waiting_since = CASE WHEN req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL THEN clock_timestamp() ELSE waiting_since END
		WHERE id = $1 AND state IN ('QUEUED', 'RETRYING')
		RETURNING updated_at, assignment_fallback_reason;`, job.ID, attemptID, reasonParam).Scan(&updatedAt, &fallbackReason)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrNoQueuedJobs
		}
		return nil, mapPgError(err)
	}

	details := map[string]any{"worker_id": workerID, "attempt_no": nextAttemptNo, "policy": policy}
	if reason != "" {
		details["fallback_reason"] = reason
	}
	rawDetails, _ := json.Marshal(details)
	if _, err := tx.Exec(ctx, `
		INSERT INTO job_events (job_id, attempt_id, event_type, from_state, to_state, details, created_at)
		VALUES ($1, $2, $3, $4, 'RUNNING', $5, clock_timestamp());`,
		job.ID, attemptID, domain.JobEventDispatched, fromState, rawDetails); err != nil {
		return nil, mapPgError(err)
	}
	job.State = domain.StateRunning
	job.CurrentAttemptID = attemptID
	job.UpdatedAt = updatedAt
	job.AssignmentFallbackReason = fallbackReason
	return &storage.AssignedClaim{
		Job: &job,
		Attempt: &domain.Attempt{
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
		},
		Policy:         policy,
		FallbackReason: reason,
	}, nil
}
