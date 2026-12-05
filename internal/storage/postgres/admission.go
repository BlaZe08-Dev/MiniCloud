package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
)

// Admission of ADR-0023 slice V2-3c in PostgreSQL. SQL reads the inputs (the job's requirements,
// the node snapshot, the job's DECLINED attempts, database time) and domain.Admit decides: the rules
// are written once, in Go (Section 5.2). The one exception is the static candidate filter
// holdable(j) (Sections 3.5 and 6.1.1), a boolean that only removes jobs the Go rules refuse anyway.
// The AST guard of security_test.go forbids building SQL from pieces, so its text is written out in
// each query that uses it (passCandidateSQL, claimScanReadSQL); submit and the sweeper steps call
// domain.Holdable through holdableTx. TestConformance_Holdable_SQLMatchesDomain checks both SQL
// copies and the submit result against the Go function.
//
// Lock order (ADR-0022 Section 7.4): jobs -> nodes -> workers -> attempts -> results -> job_events.
// nodes is locked FOR NO KEY UPDATE, only for a job with memory demand, under lock_timeout.

var _ storage.PlacementConfigurable = (*Repository)(nil)

// SetPlacementSettings sets the placement inputs of SubmitJob and DispatchNextJob (storage
// PlacementSettings). Safe to call while requests run.
func (r *Repository) SetPlacementSettings(s storage.PlacementSettings) {
	r.placementMu.Lock()
	defer r.placementMu.Unlock()
	r.placement = s
}

// placementSettings returns a copy of the settings under the read lock.
func (r *Repository) placementSettings() storage.PlacementSettings {
	r.placementMu.RLock()
	defer r.placementMu.RUnlock()
	return r.placement
}

// readRequirementsTx reads the requirement columns of a job. nil means none (rule 0).
func readRequirementsTx(ctx context.Context, tx pgx.Tx, jobID string) (*domain.Requirements, error) {
	var p jobPlacementScan
	if err := tx.QueryRow(ctx, `SELECT req_memory_mb::bigint, req_os, req_arch FROM jobs WHERE id = $1;`, jobID).
		Scan(&p.memoryMB, &p.os, &p.arch); err != nil {
		return nil, mapPgError(err)
	}
	var j domain.Job
	p.apply(&j)
	return j.Requirements, nil
}

// lockNodeTx takes the nodes row FOR NO KEY UPDATE under timeout, inside a savepoint, and restores
// the transaction's lock_timeout afterwards. It returns false when the lock timed out (the savepoint
// is rolled back and the transaction stays usable). A missing node row returns true: rule 1 then
// refuses on the snapshot.
func lockNodeTx(ctx context.Context, tx pgx.Tx, nodeID string, timeout time.Duration) (bool, error) {
	var prev string
	if err := tx.QueryRow(ctx, `SELECT current_setting('lock_timeout');`).Scan(&prev); err != nil {
		return false, mapPgError(err)
	}
	sp, err := tx.Begin(ctx)
	if err != nil {
		return false, mapPgError(err)
	}
	if _, err := sp.Exec(ctx, `SELECT set_config('lock_timeout', $1, true);`, lockTimeoutSetting(timeout)); err != nil {
		_ = sp.Rollback(ctx)
		return false, mapPgError(err)
	}
	var id string
	err = sp.QueryRow(ctx, `SELECT id FROM nodes WHERE id = $1 FOR NO KEY UPDATE;`, nodeID).Scan(&id)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		_ = sp.Rollback(ctx)
		if isLockNotAvailable(err) {
			return false, nil
		}
		return false, mapPgError(err)
	}
	if err := sp.Commit(ctx); err != nil {
		return false, mapPgError(err)
	}
	if _, err := tx.Exec(ctx, `SELECT set_config('lock_timeout', $1, true);`, prev); err != nil {
		return false, mapPgError(err)
	}
	return true, nil
}

// declinesTx returns the DECLINED attempts of a job (rule 6 input; domain.Admit applies the window).
func declinesTx(ctx context.Context, tx pgx.Tx, jobID string) ([]domain.DeclineRecord, error) {
	rows, err := tx.Query(ctx, `
		SELECT worker_id, COALESCE(node_id, ''), decline_reason, finished_at FROM attempts
		WHERE job_id = $1 AND state = 'DECLINED' AND finished_at IS NOT NULL;`, jobID)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer rows.Close()
	var out []domain.DeclineRecord
	for rows.Next() {
		var d domain.DeclineRecord
		var reason string
		if err := rows.Scan(&d.WorkerID, &d.NodeID, &reason, &d.FinishedAt); err != nil {
			return nil, mapPgError(err)
		}
		d.Reason = domain.DeclineReason(reason)
		out = append(out, d)
	}
	return out, mapPgError(rows.Err())
}

// admitTx runs rules 0 to 6 for req on worker workerID, whose node is nodeID (nil: legacy), on
// database time, inside tx.
func admitTx(ctx context.Context, tx pgx.Tx, jobID string, req *domain.Requirements, workerID string, nodeID *string, checks bool, mem domain.MemoryHeadroom, cooldown time.Duration) (bool, error) {
	if req.IsEmpty() {
		return true, nil // rule 0
	}
	w := domain.PlacementWorker{WorkerID: workerID, ChecksResources: checks}
	if nodeID != nil {
		snap, err := nodeSnapshotTx(ctx, tx, *nodeID)
		if err != nil && !errors.Is(err, domain.ErrNodeNotFound) {
			return false, err
		}
		w.Node = snap
	}
	declines, err := declinesTx(ctx, tx, jobID)
	if err != nil {
		return false, err
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp();`).Scan(&now); err != nil {
		return false, mapPgError(err)
	}
	ok, _ := domain.Admit(domain.AdmissionInput{
		Requirements: req, Worker: w, Declines: declines, Memory: mem, Cooldown: cooldown, Now: now.UTC(),
	})
	return ok, nil
}

// workerPlacementTx reads a worker's node and checks_resources without a lock.
func workerPlacementTx(ctx context.Context, tx pgx.Tx, workerID string) (*string, bool, error) {
	var node *string
	var checks bool
	err := tx.QueryRow(ctx, `SELECT node_id, checks_resources FROM workers WHERE id = $1;`, workerID).Scan(&node, &checks)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, domain.ErrWorkerNotFound
	}
	return node, checks, mapPgError(err)
}

func sameNode(a, b *string) bool {
	return (a == nil && b == nil) || (a != nil && b != nil && *a == *b)
}

// holdableTx is holdable(j) with its reason (domain.Holdable) for a job with requirements, over the
// workers present for its type at database time (HEALTHY, heartbeat within workerTimeout, supports
// the type; busy or not) and their nodes' current hardware rows. It locks nothing.
func holdableTx(ctx context.Context, tx pgx.Tx, req *domain.Requirements, taskType string, workerTimeout time.Duration, mem domain.MemoryHeadroom) (domain.HoldableResult, error) {
	rows, err := tx.Query(ctx, `
		SELECT w.id, w.checks_resources, w.node_id, h.os, h.arch, h.memory_total_bytes
		FROM workers w
		LEFT JOIN LATERAL (
			SELECT nh.os, nh.arch, nh.memory_total_bytes FROM node_hardware nh
			WHERE nh.node_id = w.node_id ORDER BY nh.version DESC LIMIT 1
		) h ON TRUE
		WHERE w.status = 'HEALTHY'
		  AND w.last_heartbeat_at > clock_timestamp() - make_interval(secs => $2::double precision)
		  AND $1::text = ANY(w.supported_tasks)
		ORDER BY w.id;`, taskType, workerTimeout.Seconds())
	if err != nil {
		return domain.HoldableResult{}, mapPgError(err)
	}
	defer rows.Close()
	var present []domain.PlacementWorker
	for rows.Next() {
		var pw domain.PlacementWorker
		var node, os, arch *string
		var total *int64
		if err := rows.Scan(&pw.WorkerID, &pw.ChecksResources, &node, &os, &arch, &total); err != nil {
			return domain.HoldableResult{}, mapPgError(err)
		}
		if node != nil {
			pw.Node = &domain.NodeSnapshot{NodeID: *node}
			if os != nil {
				pw.Node.Hardware = &domain.NodeHardware{OS: *os, Arch: *arch, MemoryTotalBytes: total}
			}
		}
		present = append(present, pw)
	}
	if err := rows.Err(); err != nil {
		return domain.HoldableResult{}, mapPgError(err)
	}
	return domain.Holdable(req, taskType, present, mem), nil
}
