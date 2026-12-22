package postgres

import (
	"context"
	"encoding/json"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/jackc/pgx/v5"
)

// Audit events (ADR-0025 Section 9, migration 000017). insertAudit runs inside the transaction of the
// change it records; audit_events is last in the lock order and nothing else locks it.

// auditInsertLockID is a fixed advisory lock key ("MCAudit") used to serialize audit_events
// inserts until transaction commit, ensuring BIGSERIAL ids become visible in id order so
// after_id paging never skips a late-committing row (ADR-0028 Section 20.2).
const auditInsertLockID int64 = 0x4d434175646974

func insertAudit(ctx context.Context, tx pgx.Tx, ev *storage.AuditEvent) error {
	details, err := json.Marshal(ev.Details)
	if err != nil {
		return err
	}
	// Serialize audit inserts until commit so BIGSERIAL ids become visible in id order;
	// audit_events is last in the lock order, so taking this lock here cannot invert lock order.
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, auditInsertLockID); err != nil {
		return mapAuthErr(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_events (actor_kind, actor_id, event, target, details) VALUES ($1, $2, $3, $4, $5)`,
		ev.ActorKind, ev.ActorID, ev.Event, ev.Target, details)
	return mapAuthErr(err)
}

// inTx runs fn in one transaction and commits when fn returns nil.
func (r *Repository) inTx(ctx context.Context, fn func(tx pgx.Tx) error) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return mapAuthErr(err)
	}
	defer tx.Rollback(ctx)
	if err := fn(tx); err != nil {
		return err
	}
	return mapAuthErr(tx.Commit(ctx))
}

func (r *Repository) ListAuditEvents(ctx context.Context, since time.Duration, limit int) ([]*storage.AuditEvent, error) {
	defer r.observe("ListAuditEvents", time.Now())
	rows, err := r.pool.Query(ctx, `SELECT id, at, actor_kind, actor_id, event, target, details FROM audit_events
		WHERE $1::bigint <= 0 OR at >= now() - $1::bigint * interval '1 microsecond' ORDER BY at DESC, id DESC LIMIT $2`,
		since.Microseconds(), limit)
	if err != nil {
		return nil, mapAuthErr(err)
	}
	return collectAuditRows(rows)
}

func (r *Repository) ListAuditEventsAfter(ctx context.Context, afterID int64, since time.Duration, limit int) ([]*storage.AuditEvent, error) {
	defer r.observe("ListAuditEventsAfter", time.Now())
	rows, err := r.pool.Query(ctx, `SELECT id, at, actor_kind, actor_id, event, target, details FROM audit_events
		WHERE id > $1 AND ($2::bigint <= 0 OR at >= now() - $2::bigint * interval '1 microsecond') ORDER BY id ASC LIMIT $3`,
		afterID, since.Microseconds(), limit)
	if err != nil {
		return nil, mapAuthErr(err)
	}
	return collectAuditRows(rows)
}

func collectAuditRows(rows pgx.Rows) ([]*storage.AuditEvent, error) {
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*storage.AuditEvent, error) {
		var e storage.AuditEvent
		return &e, row.Scan(&e.ID, &e.At, &e.ActorKind, &e.ActorID, &e.Event, &e.Target, &e.Details)
	})
	if out == nil {
		out = []*storage.AuditEvent{}
	}
	return out, mapAuthErr(err)
}

// DeleteExpiredAuditEvents is the retention delete of Section 9.2: one bounded statement, its own
// transaction, the database clock decides age.
func (r *Repository) DeleteExpiredAuditEvents(ctx context.Context, retention time.Duration, limit int) (int, error) {
	defer r.observe("DeleteExpiredAuditEvents", time.Now())
	if retention <= 0 || limit <= 0 {
		return 0, nil
	}
	tag, err := r.pool.Exec(ctx, `DELETE FROM audit_events WHERE id IN (SELECT id FROM audit_events
		WHERE at < now() - $1 * interval '1 microsecond' ORDER BY at LIMIT $2)`, retention.Microseconds(), limit)
	if err != nil {
		return 0, mapAuthErr(err)
	}
	return int(tag.RowsAffected()), nil
}
