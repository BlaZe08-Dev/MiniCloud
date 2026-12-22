package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
)

// Node storage (ADR-0022, slice V2-1b).
//
// Locking: node registration locks the node row FOR NO KEY UPDATE and never FOR UPDATE
// (ADR-0022 Section 7.4: the foreign keys take FOR KEY SHARE, which does not conflict with it).
// Telemetry takes FOR KEY SHARE on the node row. No existing path takes a node lock, and the
// documented lock order (jobs, workers, attempts, results, job_events) is unchanged.

// fkWorkersNode is the constraint of workers.node_id. mapPgError maps a violation of exactly this
// constraint to domain.ErrNodeNotFound (task V2-1b clarification K2).
const fkWorkersNode = "fk_workers_node"

// fkNodeTelemetryNode is the default name PostgreSQL gives the inline foreign key of
// node_telemetry.node_id; RecordNodeTelemetry maps exactly this one to ErrNodeNotFound as defence
// in depth behind its existence check.
const fkNodeTelemetryNode = "node_telemetry_node_id_fkey"

// RegisterNode implements storage.Repository, following ADR-0022 Section 8.1 step by step. Database
// time is read once, after the node row lock, and that single value serves the rate-limit decision
// and every timestamp the transaction writes, so the decision and the stored time agree.
func (r *Repository) RegisterNode(ctx context.Context, reg domain.NodeRegistration, limit domain.HardwareChangePolicy, telemetryInterval time.Duration) (*domain.NodeRegistrationResult, error) {
	defer r.observe("RegisterNode", time.Now())
	if err := reg.Validate(); err != nil {
		return nil, err
	}
	hash := reg.Hardware.ContentHash()
	intervalMS := telemetryInterval.Milliseconds()

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, mapPgError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Step 1: create the node if it is new; write nothing for an existing one.
	if _, err := tx.Exec(ctx, `
		INSERT INTO nodes (id, display_name, created_at, last_seen_at, telemetry_interval_ms)
		VALUES ($1, $2, clock_timestamp(), clock_timestamp(), $3)
		ON CONFLICT (id) DO NOTHING;`, reg.NodeID, reg.DisplayName, intervalMS); err != nil {
		return nil, mapPgError(err)
	}

	// Step 2: serialise concurrent registrations of this ID without a key update.
	var storedName string
	var lastSeenAt time.Time
	var storedIntervalMS int64
	if err := tx.QueryRow(ctx, `
		SELECT display_name, last_seen_at, telemetry_interval_ms FROM nodes WHERE id = $1 FOR NO KEY UPDATE;`, reg.NodeID).Scan(&storedName, &lastSeenAt, &storedIntervalMS); err != nil {
		return nil, mapPgError(err)
	}

	// Database time, once, after the lock.
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT clock_timestamp();`).Scan(&now); err != nil {
		return nil, mapPgError(err)
	}

	// Step 3: the kept hardware rows, newest first (at most MaxHardwareHistory). The newest gives the
	// hash; all of them feed the change limit, read under the lock of step 2.
	var (
		haveRow    bool
		newestVer  int
		newestHash string
		history    []domain.HardwareVersionTime
	)
	hRows, err := tx.Query(ctx, `
		SELECT version, content_hash, reported_at FROM node_hardware
		WHERE node_id = $1 ORDER BY version DESC LIMIT $2;`, reg.NodeID, domain.MaxHardwareHistory)
	if err != nil {
		return nil, mapPgError(err)
	}
	for hRows.Next() {
		var h domain.HardwareVersionTime
		var hash string
		if err := hRows.Scan(&h.Version, &hash, &h.ReportedAt); err != nil {
			hRows.Close()
			return nil, mapPgError(err)
		}
		if !haveRow {
			haveRow, newestVer, newestHash = true, h.Version, hash
		}
		history = append(history, h)
	}
	hRows.Close()
	if err := hRows.Err(); err != nil {
		return nil, mapPgError(err)
	}

	updateNode := func() error {
		_, err := tx.Exec(ctx, `UPDATE nodes SET display_name = $2, last_seen_at = $3, telemetry_interval_ms = $4 WHERE id = $1;`,
			reg.NodeID, reg.DisplayName, now, intervalMS)
		return err
	}
	insertHardware := func(version int) error {
		hw := reg.Hardware
		_, err := tx.Exec(ctx, `
			INSERT INTO node_hardware (node_id, version, contract_version, agent_version, os, arch, cpu_model,
				cpu_logical_cores, cpu_physical_cores, memory_total_bytes, disk_total_bytes, gpu_count, gpu_model,
				gpu_vram_total_bytes, content_hash, reported_at)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16);`,
			reg.NodeID, version, reg.ContractVersion, reg.AgentVersion, hw.OS, hw.Arch, hw.CPUModel,
			hw.CPULogicalCores, hw.CPUPhysicalCores, hw.MemoryTotalBytes, hw.DiskTotalBytes, hw.GPUCount, hw.GPUModel,
			hw.GPUVRAMTotalBytes, hash, now)
		return err
	}

	// Step 4: decide on database time.
	version := newestVer
	switch {
	case !haveRow:
		if err := updateNode(); err != nil {
			return nil, mapPgError(err)
		}
		version = 1
		if err := insertHardware(version); err != nil {
			return nil, mapPgError(err)
		}
	case newestHash == hash:
		// Same hash: no hardware row, never limited. Write the nodes row only when the name or the
		// assigned interval changed or last_seen_at is NodeLastSeenRefresh old.
		seenRecently := now.Sub(lastSeenAt) < domain.NodeLastSeenRefresh
		if storedName != reg.DisplayName || storedIntervalMS != intervalMS || !seenRecently {
			if err := updateNode(); err != nil {
				return nil, mapPgError(err)
			}
		}
	default:
		if retryAfter, limited := domain.HardwareChangeLimit(history, now, limit); limited {
			// Nothing was written for an existing node; the deferred rollback also covers the
			// no-op insert of step 1.
			return nil, &domain.NodeRateLimitedError{RetryAfter: retryAfter}
		}
		if err := updateNode(); err != nil {
			return nil, mapPgError(err)
		}
		version = newestVer + 1
		if err := insertHardware(version); err != nil {
			return nil, mapPgError(err)
		}
		// Keep exactly the newest MaxHardwareHistory rows; the current row is never pruned.
		if _, err := tx.Exec(ctx, `DELETE FROM node_hardware WHERE node_id = $1 AND version <= $2;`,
			reg.NodeID, version-domain.MaxHardwareHistory); err != nil {
			return nil, mapPgError(err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, mapPgError(err)
	}
	return &domain.NodeRegistrationResult{HardwareVersion: version, TelemetryInterval: telemetryInterval}, nil
}

// RecordNodeTelemetry implements storage.Repository (ADR-0022 Section 3.3). One transaction, two
// statements. Statement 1 is the existence read with FOR KEY SHARE; it also returns created_at and
// the database time, read once. Order of outcomes: no row is ErrNodeNotFound (the upsert never
// runs); then sampled_at = dbNow - sample_age_ms strictly before created_at is ErrInvalidRequest
// (nothing is written); then the conditional upsert, which is passed the same dbNow-derived values
// so the stored sampled_at is the value that was checked. Zero upsert rows means ErrTelemetryOutOfOrder
// and nothing changed. The upsert also writes expires_at = dbNow + 3 x the interval read in statement 1
// (the one stored before this report). An accepted report then stores telemetryInterval on the node
// row, only when it differs, so a steady stream never writes nodes (ADR-0022 Section 8.3).
func (r *Repository) RecordNodeTelemetry(ctx context.Context, nodeID string, report domain.NodeTelemetryReport, telemetryInterval time.Duration) error {
	defer r.observe("RecordNodeTelemetry", time.Now())
	if err := report.Validate(); err != nil {
		return err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return mapPgError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var createdAt, dbNow time.Time
	var prevIntervalMS int64
	if err := tx.QueryRow(ctx, `SELECT created_at, clock_timestamp(), telemetry_interval_ms FROM nodes WHERE id = $1 FOR KEY SHARE;`,
		nodeID).Scan(&createdAt, &dbNow, &prevIntervalMS); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrNodeNotFound
		}
		return mapPgError(err)
	}
	sampledAt := dbNow.Add(-time.Duration(report.SampleAgeMS) * time.Millisecond)
	if sampledAt.Before(createdAt) {
		return fmt.Errorf("%w: sample_age_ms puts sampled_at before the node was created", domain.ErrInvalidRequest)
	}

	var seq int64
	err = tx.QueryRow(ctx, `
		INSERT INTO node_telemetry AS t
			(node_id, contract_version, session_id, seq, received_at, sampled_at,
			 cpu_load_1m_milli, memory_available_bytes, disk_free_bytes, expires_at)
		VALUES ($1, $2, $3, $4, $5, $9, $6, $7, $8, $10)
		ON CONFLICT (node_id) DO UPDATE SET
			contract_version = EXCLUDED.contract_version, session_id = EXCLUDED.session_id,
			seq = EXCLUDED.seq, received_at = EXCLUDED.received_at, sampled_at = EXCLUDED.sampled_at,
			expires_at = EXCLUDED.expires_at,
			cpu_load_1m_milli = EXCLUDED.cpu_load_1m_milli,
			memory_available_bytes = EXCLUDED.memory_available_bytes,
			disk_free_bytes = EXCLUDED.disk_free_bytes
		WHERE t.session_id <> EXCLUDED.session_id OR t.seq < EXCLUDED.seq
		RETURNING seq;`,
		nodeID, report.ContractVersion, report.SessionID, report.Seq, dbNow,
		report.CPULoad1mMilli, report.MemoryAvailableBytes, report.DiskFreeBytes, sampledAt,
		domain.TelemetryExpiresAt(dbNow, time.Duration(prevIntervalMS)*time.Millisecond)).Scan(&seq)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return domain.ErrTelemetryOutOfOrder
		}
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" && pgErr.ConstraintName == fkNodeTelemetryNode {
			return domain.ErrNodeNotFound
		}
		return mapPgError(err)
	}
	if ms := telemetryInterval.Milliseconds(); ms != prevIntervalMS {
		if _, err := tx.Exec(ctx, `UPDATE nodes SET telemetry_interval_ms = $2 WHERE id = $1;`, nodeID, ms); err != nil {
			return mapPgError(err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return mapPgError(err)
	}
	return nil
}

// GetNode implements storage.Repository.
func (r *Repository) GetNode(ctx context.Context, nodeID string) (*domain.NodeView, error) {
	defer r.observe("GetNode", time.Now())
	views, err := r.loadNodeViews(ctx, &nodeID, "", 0)
	if err != nil {
		return nil, err
	}
	if len(views) == 0 {
		return nil, domain.ErrNodeNotFound
	}
	return views[0], nil
}

// ListNodes implements storage.Repository: it selects the page of node IDs first (id > afterID,
// ORDER BY id, LIMIT), then loads hardware, telemetry and worker IDs only for those IDs in the same
// read-only REPEATABLE READ transaction.
func (r *Repository) ListNodes(ctx context.Context, afterID string, limit int) ([]*domain.NodeView, error) {
	defer r.observe("ListNodes", time.Now())
	if err := domain.ValidateNodePageLimit(limit); err != nil {
		return nil, err
	}
	if strings.IndexByte(afterID, 0) >= 0 {
		return nil, fmt.Errorf("%w: cursor contains NUL", domain.ErrInvalidRequest)
	}
	return r.loadNodeViews(ctx, nil, afterID, limit)
}

// CountNodes implements storage.Repository.
func (r *Repository) CountNodes(ctx context.Context) (int, error) {
	defer r.observe("CountNodes", time.Now())
	var n int
	if err := r.pool.QueryRow(ctx, `SELECT count(*) FROM nodes;`).Scan(&n); err != nil {
		return 0, mapPgError(err)
	}
	return n, nil
}

// loadNodeViews reads one node (only != nil) or one page of nodes (id > afterID, at most limit)
// with their current hardware, latest telemetry and worker IDs inside one read-only REPEATABLE READ
// transaction, so the view is one consistent snapshot. Rows are ordered by node ID and the result
// is never nil. The three child queries are restricted to the selected IDs.
func (r *Repository) loadNodeViews(ctx context.Context, only *string, afterID string, limit int) ([]*domain.NodeView, error) {
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return nil, mapPgError(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	return loadNodeViewsTx(ctx, tx, only, afterID, limit)
}

// loadNodeViewsTx is loadNodeViews inside the caller's transaction.
func loadNodeViewsTx(ctx context.Context, tx pgx.Tx, only *string, afterID string, limit int) ([]*domain.NodeView, error) {
	var idQuery string
	var idArgs []any
	if only != nil {
		idQuery, idArgs = `SELECT id FROM nodes WHERE id = $1;`, []any{*only}
	} else {
		idQuery, idArgs = `SELECT id FROM nodes WHERE id > $1 ORDER BY id LIMIT $2;`, []any{afterID, limit}
	}
	idRows, err := tx.Query(ctx, idQuery, idArgs...)
	if err != nil {
		return nil, mapPgError(err)
	}
	ids := []string{}
	for idRows.Next() {
		var id string
		if err := idRows.Scan(&id); err != nil {
			idRows.Close()
			return nil, mapPgError(err)
		}
		ids = append(ids, id)
	}
	idRows.Close()
	if err := idRows.Err(); err != nil {
		return nil, mapPgError(err)
	}
	views := []*domain.NodeView{}
	if len(ids) == 0 {
		return views, nil
	}

	rows, err := tx.Query(ctx, `
		SELECT id, display_name, created_at, last_seen_at, telemetry_interval_ms FROM nodes
		WHERE id = ANY($1) ORDER BY id;`, ids)
	if err != nil {
		return nil, mapPgError(err)
	}
	byID := map[string]*domain.NodeView{}
	for rows.Next() {
		v := &domain.NodeView{WorkerIDs: []string{}}
		if err := rows.Scan(&v.ID, &v.DisplayName, &v.CreatedAt, &v.LastSeenAt, &v.TelemetryIntervalMS); err != nil {
			rows.Close()
			return nil, mapPgError(err)
		}
		v.CreatedAt, v.LastSeenAt = v.CreatedAt.UTC(), v.LastSeenAt.UTC()
		views = append(views, v)
		byID[v.ID] = v
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, mapPgError(err)
	}

	hwRows, err := tx.Query(ctx, `
		SELECT DISTINCT ON (node_id) node_id, version, contract_version, agent_version, os, arch, cpu_model,
		       cpu_logical_cores, cpu_physical_cores, memory_total_bytes, disk_total_bytes, gpu_count, gpu_model,
		       gpu_vram_total_bytes, reported_at
		FROM node_hardware
		WHERE node_id = ANY($1)
		ORDER BY node_id, version DESC;`, ids)
	if err != nil {
		return nil, mapPgError(err)
	}
	for hwRows.Next() {
		var nodeID string
		var h domain.NodeHardwareView
		if err := hwRows.Scan(&nodeID, &h.Version, &h.ContractVersion, &h.AgentVersion, &h.OS, &h.Arch, &h.CPUModel,
			&h.CPULogicalCores, &h.CPUPhysicalCores, &h.MemoryTotalBytes, &h.DiskTotalBytes, &h.GPUCount, &h.GPUModel,
			&h.GPUVRAMTotalBytes, &h.ReportedAt); err != nil {
			hwRows.Close()
			return nil, mapPgError(err)
		}
		h.ReportedAt = h.ReportedAt.UTC()
		if v := byID[nodeID]; v != nil {
			v.Hardware = &h
		}
	}
	hwRows.Close()
	if err := hwRows.Err(); err != nil {
		return nil, mapPgError(err)
	}

	tRows, err := tx.Query(ctx, `
		SELECT node_id, contract_version, received_at, sampled_at, expires_at, clock_timestamp() >= expires_at,
		       cpu_load_1m_milli, memory_available_bytes, disk_free_bytes
		FROM node_telemetry WHERE node_id = ANY($1);`, ids)
	if err != nil {
		return nil, mapPgError(err)
	}
	for tRows.Next() {
		var nodeID string
		var t domain.NodeTelemetryView
		if err := tRows.Scan(&nodeID, &t.ContractVersion, &t.ReceivedAt, &t.SampledAt, &t.ExpiresAt, &t.Stale,
			&t.CPULoad1mMilli, &t.MemoryAvailableBytes, &t.DiskFreeBytes); err != nil {
			tRows.Close()
			return nil, mapPgError(err)
		}
		t.ReceivedAt, t.SampledAt, t.ExpiresAt = t.ReceivedAt.UTC(), t.SampledAt.UTC(), t.ExpiresAt.UTC()
		if v := byID[nodeID]; v != nil {
			v.Telemetry = &t
		}
	}
	tRows.Close()
	if err := tRows.Err(); err != nil {
		return nil, mapPgError(err)
	}

	wRows, err := tx.Query(ctx, `
		SELECT node_id, id FROM workers
		WHERE node_id = ANY($1) ORDER BY id;`, ids)
	if err != nil {
		return nil, mapPgError(err)
	}
	for wRows.Next() {
		var nodeID, workerID string
		if err := wRows.Scan(&nodeID, &workerID); err != nil {
			wRows.Close()
			return nil, mapPgError(err)
		}
		if v := byID[nodeID]; v != nil {
			v.WorkerIDs = append(v.WorkerIDs, workerID)
		}
	}
	wRows.Close()
	if err := wRows.Err(); err != nil {
		return nil, mapPgError(err)
	}
	return views, nil
}
