package postgres

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// Placement storage of ADR-0023 slice V2-3b: the requirement and unplaceable columns of jobs, the
// node and demand snapshots of attempts, and the reserved and recent inputs of a node.

// SubmitJob and CreateJob write, and GetJob reads, the jobs columns req_memory_mb, req_os, req_arch,
// unplaceable_since, unplaceable_reason, unplaceable_detail, unplaceable_episode_at and waiting_since
// in this order (jobPlacementArgs, jobPlacementScan). Every claim path writes the attempt's node_id
// (the claiming worker's current node, read under its row lock) and demand_memory_mb from the job,
// only for a job with requirements (ADR-0023 Section 5.4). The SQL is written out at each site: the
// AST guard of security_test.go allows no concatenated query text.

// validateRequirements rejects invalid requirements with domain.ErrInvalidRequest before the CHECK
// would, so both repositories return the same error. An empty object is stored as NULL columns.
func validateRequirements(job *domain.Job) error {
	if job.Requirements.IsEmpty() {
		return nil
	}
	return job.Requirements.Validate()
}

func jobPlacementArgs(job *domain.Job) []any {
	var mem *int64
	var os, arch *string
	if req := job.Requirements; req != nil {
		mem, os, arch = req.MemoryMB, req.OS, req.Arch
	}
	return []any{mem, os, arch,
		job.UnplaceableSince, (*string)(job.UnplaceableReason), job.UnplaceableDetail, job.UnplaceableEpisodeAt, job.WaitingSince}
}

// submitPlacementArgs are jobPlacementArgs for SubmitJob: the requirements as given, and the
// unplaceable columns and waiting_since NULL, because submit computes them (submitPlacementTx).
func submitPlacementArgs(job *domain.Job) []any {
	args := jobPlacementArgs(job)
	for i := 3; i < len(args); i++ {
		args[i] = nil
	}
	return args
}

// submitPlacementTx is the submit half of ADR-0023 Sections 6.1.3 and 6.1.4, inside the submit
// transaction after the insert: for a job with requirements, waiting_since is set to database time,
// holdable(j) is evaluated (domain.Holdable over the present workers, no lock on workers or nodes)
// and, when false, unplaceable_since (database time), unplaceable_reason and unplaceable_detail are
// set. No event is written: the sweeper writes JOB_UNPLACEABLE when the episode starts. A job
// without requirements runs no extra query. job receives the stored values.
func (r *Repository) submitPlacementTx(ctx context.Context, tx pgx.Tx, job *domain.Job) error {
	job.UnplaceableSince, job.UnplaceableReason, job.UnplaceableDetail, job.UnplaceableEpisodeAt, job.WaitingSince = nil, nil, nil, nil, nil
	if job.Requirements.IsEmpty() {
		return nil
	}
	ps := r.placementSettings()
	h, err := holdableTx(ctx, tx, job.Requirements, job.TaskType, ps.WorkerTimeout, ps.Memory)
	if err != nil {
		return err
	}
	var reason, detail *string
	if !h.Holdable {
		rs, d := string(h.Reason), h.Detail
		reason, detail = &rs, &d
	}
	var waiting time.Time
	var since *time.Time
	if err := tx.QueryRow(ctx, `
		UPDATE jobs SET waiting_since = clock_timestamp(),
		       unplaceable_since = CASE WHEN $2::text IS NULL THEN NULL ELSE clock_timestamp() END,
		       unplaceable_reason = $2, unplaceable_detail = $3
		WHERE id = $1
		RETURNING waiting_since, unplaceable_since;`, job.ID, reason, detail).Scan(&waiting, &since); err != nil {
		return mapPgError(err)
	}
	waiting = waiting.UTC()
	job.WaitingSince = &waiting
	if since != nil {
		u := since.UTC()
		job.UnplaceableSince = &u
		job.UnplaceableReason = (*domain.UnplaceableReason)(reason)
		job.UnplaceableDetail = detail
	}
	return nil
}

// markWaitingTx sets waiting_since to database time for a job with requirements that became waiting
// again by a retry (ADR-0023 Section 6.1.3). Its own statement, run only on the RETRYING branch, so
// the commit and sweep statements of a job that does not retry never name a V2-3 column.
func markWaitingTx(ctx context.Context, tx pgx.Tx, jobID string) error {
	_, err := tx.Exec(ctx, `
		UPDATE jobs SET waiting_since = clock_timestamp()
		WHERE id = $1 AND (req_memory_mb IS NOT NULL OR req_os IS NOT NULL OR req_arch IS NOT NULL);`, jobID)
	return mapPgError(err)
}

// jobPlacementScan holds the placement columns that need a conversion.
type jobPlacementScan struct {
	memoryMB *int64
	os, arch *string
	reason   *string
}

func (p jobPlacementScan) apply(job *domain.Job) {
	if p.memoryMB != nil || p.os != nil || p.arch != nil {
		job.Requirements = &domain.Requirements{MemoryMB: p.memoryMB, OS: p.os, Arch: p.arch}
	}
	job.UnplaceableReason = (*domain.UnplaceableReason)(p.reason)
}

// NodeSnapshot returns the admission inputs of nodeID (storage.Repository.NodeSnapshot) inside one
// read-only REPEATABLE READ transaction, so the view, the active attempts and the live reservations
// are one consistent snapshot. Demand is summed by the snapshot node columns, never through
// workers.node_id (ADR-0022 Section 7.2).
func (r *Repository) NodeSnapshot(ctx context.Context, nodeID string) (*domain.NodeSnapshot, error) {
	defer r.observe("NodeSnapshot", time.Now())
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, mapPgError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return nodeSnapshotTx(ctx, tx, nodeID)
}

// nodeSnapshotTx reads the admission inputs of nodeID inside tx (NodeSnapshot, and admission in the
// pass and the claims, under the node lock).
func nodeSnapshotTx(ctx context.Context, tx pgx.Tx, nodeID string) (*domain.NodeSnapshot, error) {
	views, err := loadNodeViewsTx(ctx, tx, &nodeID, "", 0)
	if err != nil {
		return nil, err
	}
	if len(views) == 0 {
		return nil, domain.ErrNodeNotFound
	}

	// One statement: the active attempts' demand rows, then one row with the live reservations' sum
	// (started_at NULL).
	rows, err := tx.Query(ctx, `
		SELECT demand_memory_mb::bigint, started_at FROM attempts
		WHERE node_id = $1 AND state IN ('PENDING', 'RUNNING') AND demand_memory_mb IS NOT NULL
		UNION ALL
		SELECT COALESCE(SUM(req_memory_mb), 0)::bigint, NULL FROM jobs
		WHERE assigned_node_id = $1 AND assigned_worker_id IS NOT NULL AND assignment_expires_at > clock_timestamp()
		ORDER BY 2 NULLS LAST;`, nodeID)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer rows.Close()
	var active []domain.ActiveDemand
	var reservations int64
	for rows.Next() {
		var mb int64
		var started *time.Time
		if err := rows.Scan(&mb, &started); err != nil {
			return nil, mapPgError(err)
		}
		if started == nil {
			reservations = mb
			continue
		}
		active = append(active, domain.ActiveDemand{MemoryMB: mb, StartedAt: started.UTC()})
	}
	if err := rows.Err(); err != nil {
		return nil, mapPgError(err)
	}
	return views[0].Snapshot(active, reservations), nil
}
