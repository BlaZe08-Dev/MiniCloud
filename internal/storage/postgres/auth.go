package postgres

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/BlaZe08-Dev/MiniCloud/internal/storage"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var _ storage.AuthRepository = (*Repository)(nil)

// querier is what both the pool and a transaction offer.
type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

func scanClient(row pgx.Row) (*storage.APIClient, error) {
	var c storage.APIClient
	if err := row.Scan(&c.ID, &c.Name, &c.Scopes, &c.CreatedAt, &c.DisabledAt); err != nil {
		return nil, err
	}
	return &c, nil
}

func scanToken(row pgx.Row) (*storage.APIToken, error) {
	var t storage.APIToken
	if err := row.Scan(&t.ID, &t.ClientID, &t.CreatedAt, &t.ExpiresAt, &t.RevokedAt); err != nil {
		return nil, err
	}
	return &t, nil
}

func insertClient(ctx context.Context, q querier, c *storage.APIClient) error {
	if c.Scopes == nil {
		c.Scopes = []string{} // scopes is NOT NULL; no scopes is an empty set
	}
	err := q.QueryRow(ctx, `INSERT INTO api_clients (id, name, scopes) VALUES ($1, $2, $3) RETURNING created_at`,
		c.ID, c.Name, c.Scopes).Scan(&c.CreatedAt)
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return storage.ErrClientExists
	}
	return mapAuthErr(err)
}

// insertToken stores tok for clientID; expiry is added to the database clock.
func insertToken(ctx context.Context, q querier, clientID string, tok *storage.APIToken, expiry time.Duration) error {
	if err := storage.CheckTokenExpiry(expiry); err != nil {
		return err
	}
	tok.ClientID, tok.RevokedAt = clientID, nil
	return mapAuthErr(q.QueryRow(ctx, `INSERT INTO api_tokens (id, client_id, token_hash, expires_at)
		VALUES ($1, $2, $3, now() + $4 * interval '1 microsecond') RETURNING created_at, expires_at`,
		tok.ID, clientID, tok.Hash, expiry.Microseconds()).Scan(&tok.CreatedAt, &tok.ExpiresAt))
}

// mapAuthErr keeps connection and timeout errors recognisable for the API's 503 mapping.
func mapAuthErr(err error) error {
	if err == nil || errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	return mapPgError(err)
}

func (r *Repository) CreateClient(ctx context.Context, c *storage.APIClient) error {
	defer r.observe("CreateClient", time.Now())
	return r.inTx(ctx, func(tx pgx.Tx) error {
		if err := insertClient(ctx, tx, c); err != nil {
			return err
		}
		return insertAudit(ctx, tx, storage.NewAuditEvent(ctx, storage.AuditClientCreated, c.ID,
			map[string]any{"name": c.Name, "scopes": strings.Join(c.Scopes, " ")}))
	})
}

func (r *Repository) ListClients(ctx context.Context) ([]*storage.APIClient, error) {
	defer r.observe("ListClients", time.Now())
	rows, err := r.pool.Query(ctx, `SELECT id, name, scopes, created_at, disabled_at FROM api_clients ORDER BY name`)
	if err != nil {
		return nil, mapAuthErr(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*storage.APIClient, error) { return scanClient(row) })
	if out == nil {
		out = []*storage.APIClient{}
	}
	return out, mapAuthErr(err)
}

// DisableClient audits only the call that disables: disabled_at equals now() (the transaction start)
// only when this transaction set it.
func (r *Repository) DisableClient(ctx context.Context, id string) (*storage.APIClient, error) {
	defer r.observe("DisableClient", time.Now())
	var c *storage.APIClient
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		var changed bool
		c = &storage.APIClient{}
		err := tx.QueryRow(ctx, `UPDATE api_clients SET disabled_at = COALESCE(disabled_at, now())
			WHERE id = $1 RETURNING id, name, scopes, created_at, disabled_at, disabled_at = now()`, id).
			Scan(&c.ID, &c.Name, &c.Scopes, &c.CreatedAt, &c.DisabledAt, &changed)
		if errors.Is(err, pgx.ErrNoRows) {
			return storage.ErrClientNotFound
		}
		if err != nil || !changed {
			return mapAuthErr(err)
		}
		return insertAudit(ctx, tx, storage.NewAuditEvent(ctx, storage.AuditClientDisabled, c.ID, nil))
	})
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (r *Repository) CreateToken(ctx context.Context, clientName string, tok *storage.APIToken, expiry time.Duration) error {
	defer r.observe("CreateToken", time.Now())
	if err := storage.CheckTokenExpiry(expiry); err != nil {
		return err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return mapAuthErr(err)
	}
	defer tx.Rollback(ctx)
	// FOR SHARE: a concurrent DisableClient waits, so no token is created for a client disabled
	// before this commit.
	var (
		clientID string
		disabled *time.Time
	)
	err = tx.QueryRow(ctx, `SELECT id, disabled_at FROM api_clients WHERE name = $1 FOR SHARE`, clientName).Scan(&clientID, &disabled)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return storage.ErrClientNotFound
	case err != nil:
		return mapAuthErr(err)
	case disabled != nil:
		return storage.ErrClientDisabled
	}
	if err := insertToken(ctx, tx, clientID, tok, expiry); err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, storage.NewAuditEvent(ctx, storage.AuditTokenCreated, tok.ID, map[string]any{"client_id": clientID})); err != nil {
		return err
	}
	return mapAuthErr(tx.Commit(ctx))
}

func (r *Repository) ListTokens(ctx context.Context) ([]*storage.APIToken, error) {
	defer r.observe("ListTokens", time.Now())
	rows, err := r.pool.Query(ctx, `SELECT id, client_id, created_at, expires_at, revoked_at FROM api_tokens ORDER BY created_at, id`)
	if err != nil {
		return nil, mapAuthErr(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (*storage.APIToken, error) { return scanToken(row) })
	if out == nil {
		out = []*storage.APIToken{}
	}
	return out, mapAuthErr(err)
}

// RevokeToken audits only the call that revokes (see DisableClient).
func (r *Repository) RevokeToken(ctx context.Context, id string) (*storage.APIToken, error) {
	defer r.observe("RevokeToken", time.Now())
	var t storage.APIToken
	err := r.inTx(ctx, func(tx pgx.Tx) error {
		var changed bool
		err := tx.QueryRow(ctx, `UPDATE api_tokens SET revoked_at = COALESCE(revoked_at, now())
			WHERE id = $1 RETURNING id, client_id, created_at, expires_at, revoked_at, revoked_at = now()`, id).
			Scan(&t.ID, &t.ClientID, &t.CreatedAt, &t.ExpiresAt, &t.RevokedAt, &changed)
		if errors.Is(err, pgx.ErrNoRows) {
			return storage.ErrTokenNotFound
		}
		if err != nil || !changed {
			return mapAuthErr(err)
		}
		return insertAudit(ctx, tx, storage.NewAuditEvent(ctx, storage.AuditTokenRevoked, t.ID, map[string]any{"client_id": t.ClientID}))
	})
	if err != nil {
		return nil, err
	}
	return &t, nil
}

// AuthenticateToken is one indexed read (api_tokens.token_hash UNIQUE) joined with the client. It
// takes no lock, so it never waits on jobs or attempts (ADR-0025 Section 10, lock order).
func (r *Repository) AuthenticateToken(ctx context.Context, hash []byte) (*storage.Principal, error) {
	defer r.observe("AuthenticateToken", time.Now())
	var (
		p                         storage.Principal
		revoked, expired, disable bool
	)
	err := r.pool.QueryRow(ctx, `SELECT t.id, c.id, c.scopes, t.revoked_at IS NOT NULL, t.expires_at <= now(), c.disabled_at IS NOT NULL
		FROM api_tokens t JOIN api_clients c ON c.id = t.client_id WHERE t.token_hash = $1`, hash).
		Scan(&p.TokenID, &p.ClientID, &p.Scopes, &revoked, &expired, &disable)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return nil, storage.ErrTokenUnknown
	case err != nil:
		return nil, mapAuthErr(err)
	case revoked:
		return nil, storage.ErrTokenRevoked
	case expired:
		return nil, storage.ErrTokenExpired
	case disable:
		return nil, storage.ErrTokenClientDisabled
	}
	return &p, nil
}

// BootstrapAdmin takes a SHARE ROW EXCLUSIVE lock on api_clients (it conflicts with itself and with
// every insert), so two concurrent bootstraps cannot both see "no admin" and both insert.
func (r *Repository) BootstrapAdmin(ctx context.Context, c *storage.APIClient, tok *storage.APIToken, expiry time.Duration) error {
	defer r.observe("BootstrapAdmin", time.Now())
	if err := storage.CheckTokenExpiry(expiry); err != nil {
		return err
	}
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return mapAuthErr(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, `LOCK TABLE api_clients IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return mapAuthErr(err)
	}
	var exists bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM api_clients WHERE disabled_at IS NULL AND $1 = ANY (scopes))`,
		storage.ScopeAdmin).Scan(&exists); err != nil {
		return mapAuthErr(err)
	}
	if exists {
		return storage.ErrAdminExists
	}
	c.Scopes = []string{storage.ScopeAdmin}
	if err := insertClient(ctx, tx, c); err != nil {
		return err
	}
	if err := insertToken(ctx, tx, c.ID, tok, expiry); err != nil {
		return err
	}
	if err := insertAudit(ctx, tx, storage.BootstrapAudit(c, tok)); err != nil {
		return err
	}
	return mapAuthErr(tx.Commit(ctx))
}
