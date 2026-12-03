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
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, mapPgError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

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
