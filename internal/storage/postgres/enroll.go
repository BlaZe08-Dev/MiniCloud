package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/domain"
	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/jackc/pgx/v5"
)

// Enrollment and node credentials (ADR-0025 Sections 6.2 to 6.4, migration 000014). Lock rule: the
// paths that add or revoke credentials of a node (Enroll, RenewNodeCredential, RevokeNode) first take
// the nodes row FOR UPDATE, so a revoke can never miss a credential inserted by a concurrent enroll or
// renewal; they never lock jobs, workers or attempts. AuthenticateNodeCert takes no lock.

func scanCred(row pgx.Row) (*storage.NodeCredential, error) {
	var (
		c  storage.NodeCredential
		fp []byte
	)
	if err := row.Scan(&c.Serial, &c.NodeID, &c.DisplayName, &fp, &c.State, &c.ApprovedAt, &c.ApprovedBy,
		&c.NotBefore, &c.NotAfter, &c.IssuedAt, &c.RevokedAt); err != nil {
		return nil, err
	}
	c.Fingerprint = fp
	return &c, nil
}

func (r *Repository) CreateEnrollToken(ctx context.Context, tok *storage.EnrollmentToken, expiry time.Duration) error {
	defer r.observe("CreateEnrollToken", time.Now())
	if err := storage.CheckEnrollExpiry(expiry); err != nil {
		return err
	}
	tok.UsedAt, tok.UsedByNode, tok.RevokedAt = nil, nil, nil
	return r.inTx(ctx, func(tx pgx.Tx) error {
		if err := mapAuthErr(tx.QueryRow(ctx, `INSERT INTO enrollment_tokens (id, token_hash, node_id, created_by, expires_at)
			VALUES ($1, $2, $3, $4, now() + $5 * interval '1 microsecond') RETURNING created_at, expires_at`,
			tok.ID, tok.Hash, tok.NodeID, tok.CreatedBy, expiry.Microseconds()).Scan(&tok.CreatedAt, &tok.ExpiresAt)); err != nil {
			return err
		}
		return insertAudit(ctx, tx, storage.NewAuditEvent(ctx, storage.AuditEnrollTokenCreated, tok.ID, storage.EnrollTokenDetails(tok)))
	})
}

// RevokeEnrollToken audits only the call that revokes: revoked_at equals now() (the transaction
// start) only when this transaction set it.
func (r *Repository) RevokeEnrollToken(ctx context.Context, id string) (*storage.EnrollmentToken, error) {
	defer r.observe("RevokeEnrollToken", time.Now())
	var t storage.EnrollmentToken
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		var changed bool
		err := tx.QueryRow(ctx, `UPDATE enrollment_tokens SET revoked_at = COALESCE(revoked_at, now()) WHERE id = $1
			RETURNING id, node_id, created_by, created_at, expires_at, used_at, used_by_node, revoked_at, revoked_at = now()`, id).
			Scan(&t.ID, &t.NodeID, &t.CreatedBy, &t.CreatedAt, &t.ExpiresAt, &t.UsedAt, &t.UsedByNode, &t.RevokedAt, &changed)
		if errors.Is(err, pgx.ErrNoRows) {
			return storage.ErrEnrollTokenNotFound
		}
		if err != nil || !changed {
			return mapAuthErr(err)
		}
		return insertAudit(ctx, tx, storage.NewAuditEvent(ctx, storage.AuditEnrollTokenRevoked, t.ID, nil))
	})
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// lockNode inserts the nodes row if absent (only when displayName is non-nil) and locks it.
func lockNode(ctx context.Context, tx pgx.Tx, nodeID string, displayName *string) (bool, error) {
	if displayName != nil {
		if _, err := tx.Exec(ctx, `INSERT INTO nodes (id, display_name) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING`, nodeID, *displayName); err != nil {
			return false, mapAuthErr(err)
		}
	}
	var one int
	err := tx.QueryRow(ctx, `SELECT 1 FROM nodes WHERE id = $1 FOR UPDATE`, nodeID).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, mapAuthErr(err)
}

func insertCred(ctx context.Context, tx pgx.Tx, c *storage.NodeCredential, approved bool) error {
	q := `INSERT INTO node_credentials (serial, node_id, fingerprint_sha256, state, not_before, not_after)
		VALUES ($1, $2, $3, 'pending', $4, $5) RETURNING state, issued_at, approved_at`
	if approved {
		q = `INSERT INTO node_credentials (serial, node_id, fingerprint_sha256, state, approved_at, not_before, not_after)
		VALUES ($1, $2, $3, 'approved', now(), $4, $5) RETURNING state, issued_at, approved_at`
	}
	c.ApprovedBy, c.RevokedAt = nil, nil
	return mapAuthErr(tx.QueryRow(ctx, q, c.Serial, c.NodeID, []byte(c.Fingerprint), c.NotBefore, c.NotAfter).
		Scan(&c.State, &c.IssuedAt, &c.ApprovedAt))
}

// enrollNodeCapLockID is a fixed advisory lock key in its own key space used to serialize new
// node count checks during Enroll when nodeMaxCount > 0 (ADR-0025 Section 8).
const enrollNodeCapLockID int64 = 0x4d43456e726f6c6c

func (r *Repository) Enroll(ctx context.Context, tokenHash []byte, displayName string, cred *storage.NodeCredential) error {
	defer r.observe("Enroll", time.Now())
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return mapAuthErr(err)
	}
	defer tx.Rollback(ctx)
	// One conditional UPDATE consumes the token (A5): of two concurrent uses, the second waits on the
	// row lock, re-checks used_at IS NULL and finds no row.
	var (
		tokenID string
		bound   *string
	)
	err = tx.QueryRow(ctx, `UPDATE enrollment_tokens SET used_at = now(), used_by_node = $2
		WHERE token_hash = $1 AND used_at IS NULL AND revoked_at IS NULL AND expires_at > now()
		  AND (node_id IS NULL OR node_id = $2) RETURNING id, node_id`, tokenHash, cred.NodeID).Scan(&tokenID, &bound)
	if errors.Is(err, pgx.ErrNoRows) {
		return storage.ErrEnrollTokenInvalid
	}
	if err != nil {
		return mapAuthErr(err)
	}
	if r.nodeMaxCount > 0 {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, enrollNodeCapLockID); err != nil {
			return mapAuthErr(err)
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM nodes WHERE id = $1)`, cred.NodeID).Scan(&exists); err != nil {
			return mapAuthErr(err)
		}
		if !exists {
			var count int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM nodes`).Scan(&count); err != nil {
				return mapAuthErr(err)
			}
			if count >= r.nodeMaxCount {
				return domain.ErrNodeLimitReached
			}
		}
	}
	if _, err := lockNode(ctx, tx, cred.NodeID, &displayName); err != nil {
		return err
	}
	if bound == nil {
		var live bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM node_credentials WHERE node_id = $1
			AND revoked_at IS NULL AND not_after > now())`, cred.NodeID).Scan(&live); err != nil {
			return mapAuthErr(err)
		}
		if live {
			return storage.ErrNodeAlreadyEnrolled // rollback: the token stays unused
		}
	}
	if err := insertCred(ctx, tx, cred, false); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT display_name FROM nodes WHERE id = $1`, cred.NodeID).Scan(&cred.DisplayName); err != nil {
		return mapAuthErr(err)
	}
	if err := insertAudit(ctx, tx, storage.EnrollAudit(tokenID, cred)); err != nil {
		return err
	}
	return mapAuthErr(tx.Commit(ctx))
}

func (r *Repository) RenewNodeCredential(ctx context.Context, oldSerial string, cred *storage.NodeCredential) error {
	defer r.observe("RenewNodeCredential", time.Now())
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return mapAuthErr(err)
	}
	defer tx.Rollback(ctx)
	var nodeID string
	err = tx.QueryRow(ctx, `SELECT node_id FROM node_credentials WHERE serial = $1`, oldSerial).Scan(&nodeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return storage.ErrCredentialNotApproved
	}
	if err != nil {
		return mapAuthErr(err)
	}
	if _, err := lockNode(ctx, tx, nodeID, nil); err != nil {
		return err
	}
	// Re-read under the node lock: a revoke that committed first is seen here.
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM node_credentials WHERE serial = $1 AND state = 'approved'
		AND revoked_at IS NULL AND not_after > now())`, oldSerial).Scan(&ok); err != nil {
		return mapAuthErr(err)
	}
	if !ok {
		return storage.ErrCredentialNotApproved
	}
	cred.NodeID = nodeID
	if err := insertCred(ctx, tx, cred, true); err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, storage.NewAuditEvent(ctx, storage.AuditNodeRenewed, nodeID, storage.CredDetails(cred, "old_serial", oldSerial))); err != nil {
		return err
	}
	return mapAuthErr(tx.Commit(ctx))
}

func (r *Repository) AuthenticateNodeCert(ctx context.Context, serial string, fingerprint []byte) (*storage.NodeCredential, error) {
	defer r.observe("AuthenticateNodeCert", time.Now())
	c, err := scanCred(r.pool.QueryRow(ctx, `SELECT c.serial, c.node_id, n.display_name, c.fingerprint_sha256, c.state, c.approved_at, c.approved_by,
	c.not_before, c.not_after, c.issued_at, c.revoked_at FROM node_credentials c JOIN nodes n ON n.id = c.node_id
		WHERE c.serial = $1 AND c.fingerprint_sha256 = $2`, serial, fingerprint))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, storage.ErrCredentialUnknown
	case err != nil:
		return nil, mapAuthErr(err)
	case c.RevokedAt != nil:
		return nil, storage.ErrCredentialRevoked
	}
	return c, nil
}

func (r *Repository) ListNodeCredentials(ctx context.Context) ([]*storage.NodeCredential, error) {
	defer r.observe("ListNodeCredentials", time.Now())
	rows, err := r.pool.Query(ctx, `SELECT c.serial, c.node_id, n.display_name, c.fingerprint_sha256, c.state, c.approved_at, c.approved_by,
	c.not_before, c.not_after, c.issued_at, c.revoked_at FROM node_credentials c JOIN nodes n ON n.id = c.node_id
		ORDER BY c.node_id, c.issued_at, c.serial`)
	if err != nil {
		return nil, mapAuthErr(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*storage.NodeCredential, error) { return scanCred(row) })
	if out == nil {
		out = []*storage.NodeCredential{}
	}
	return out, mapAuthErr(err)
}

func (r *Repository) ApproveNodeCredential(ctx context.Context, nodeID string, fingerprint []byte, approvedBy string) (*storage.NodeCredential, error) {
	defer r.observe("ApproveNodeCredential", time.Now())
	var c *storage.NodeCredential
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		var err error
		c, err = scanCred(tx.QueryRow(ctx, `WITH u AS (UPDATE node_credentials SET state = 'approved', approved_at = now(), approved_by = $3
		WHERE node_id = $1 AND fingerprint_sha256 = $2 AND state = 'pending' AND revoked_at IS NULL AND not_after > now()
		RETURNING *) SELECT c.serial, c.node_id, n.display_name, c.fingerprint_sha256, c.state, c.approved_at, c.approved_by,
	c.not_before, c.not_after, c.issued_at, c.revoked_at FROM u c JOIN nodes n ON n.id = c.node_id`, nodeID, fingerprint, approvedBy))
		if errors.Is(err, pgx.ErrNoRows) {
			return storage.ErrNodeNotPending
		}
		if err != nil {
			return mapAuthErr(err)
		}
		return insertAudit(ctx, tx, storage.NewAuditEvent(ctx, storage.AuditNodeApproved, nodeID, storage.CredDetails(c)))
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (r *Repository) RevokeNode(ctx context.Context, nodeID string) (bool, error) {
	defer r.observe("RevokeNode", time.Now())
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return false, mapAuthErr(err)
	}
	defer tx.Rollback(ctx)
	if found, err := lockNode(ctx, tx, nodeID, nil); err != nil || !found {
		if err == nil {
			err = domain.ErrNodeNotFound
		}
		return false, err
	}
	rows, err := tx.Query(ctx, `SELECT c.serial, c.node_id, n.display_name, c.fingerprint_sha256, c.state, c.approved_at, c.approved_by,
	c.not_before, c.not_after, c.issued_at, c.revoked_at FROM node_credentials c JOIN nodes n ON n.id = c.node_id WHERE c.node_id = $1`, nodeID)
	if err != nil {
		return false, mapAuthErr(err)
	}
	creds, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*storage.NodeCredential, error) { return scanCred(row) })
	if err != nil {
		return false, mapAuthErr(err)
	}
	if len(creds) == 0 {
		return false, domain.ErrNodeNotFound
	}
	var now time.Time
	if err := tx.QueryRow(ctx, `SELECT now()`).Scan(&now); err != nil {
		return false, mapAuthErr(err)
	}
	wasPending := storage.DeriveNodeState(creds, now) == storage.NodeStatePending
	tag, err := tx.Exec(ctx, `UPDATE node_credentials SET revoked_at = now() WHERE node_id = $1 AND revoked_at IS NULL`, nodeID)
	if err != nil {
		return false, mapAuthErr(err)
	}
	if n := int(tag.RowsAffected()); n > 0 {
		if err := insertAudit(ctx, tx, storage.NewAuditEvent(ctx, storage.AuditNodeRevoked, nodeID, storage.RevokeNodeDetails(wasPending, n))); err != nil {
			return false, err
		}
	}
	return wasPending, mapAuthErr(tx.Commit(ctx))
}
